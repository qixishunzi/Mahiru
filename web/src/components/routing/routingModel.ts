// Pure helpers for the routing editor (sorting, reordering, match/action
// cleaning and summaries). Unit tested in __tests__/routingModel.spec.ts.

import type { RouteAction, RouteMatch, RoutingIssue, RoutingPolicy, RoutingRule } from '@/api/types'

/** Scopes from most specific to most general (docs/NETWORK.md). */
export const SCOPE_ORDER = ['user_subaccount', 'user', 'plan', 'node', 'inbound', 'core_instance', 'server', 'global'] as const

export type Scope = (typeof SCOPE_ORDER)[number]

/** Resource used to pick the scope target (null for global). */
export const SCOPE_REF: Record<Scope, string | null> = {
  user_subaccount: 'users',
  user: 'users',
  plan: 'plans',
  node: 'nodes',
  inbound: 'inbounds',
  core_instance: 'core-instances',
  server: 'servers',
  global: null,
}

export function scopeRank(scope: string): number {
  const i = (SCOPE_ORDER as readonly string[]).indexOf(scope)
  return i < 0 ? SCOPE_ORDER.length : i
}

const byId = (a: { id: string }, b: { id: string }) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0)

/** Deterministic policy order: scope specificity, priority (ascending), id. */
export function sortPolicies(list: readonly RoutingPolicy[]): RoutingPolicy[] {
  return [...list].sort((a, b) => scopeRank(a.scope) - scopeRank(b.scope) || a.priority - b.priority || byId(a, b))
}

export function groupPoliciesByScope(list: readonly RoutingPolicy[]): { scope: string; policies: RoutingPolicy[] }[] {
  const out: { scope: string; policies: RoutingPolicy[] }[] = []
  for (const p of sortPolicies(list)) {
    const last = out[out.length - 1]
    if (last && last.scope === p.scope) last.policies.push(p)
    else out.push({ scope: p.scope, policies: [p] })
  }
  return out
}

/** Compile order inside a policy: priority ascending (smaller first), then id. */
export function sortRules(list: readonly RoutingRule[]): RoutingRule[] {
  return [...list].sort((a, b) => a.priority - b.priority || byId(a, b))
}

/** Returns a copy of `list` with the item at `from` moved to index `to`. */
export function moveItem<T>(list: readonly T[], from: number, to: number): T[] {
  const out = [...list]
  if (from < 0 || from >= out.length || to < 0 || to >= out.length || from === to) return out
  const [item] = out.splice(from, 1)
  out.splice(to, 0, item as T)
  return out
}

// ---------------------------------------------------------------------------
// Match
// ---------------------------------------------------------------------------

/** String-list match conditions edited as tags. */
export const MATCH_TEXT_FIELDS = [
  'domain',
  'domain_suffix',
  'domain_keyword',
  'domain_regex',
  'ip_cidr',
  'geoip',
  'geosite',
  'port',
  'source_ip',
  'source_port',
  'inbound_tags',
  'protocol',
] as const

/** Id-list match conditions edited with resource selects. */
export const MATCH_REF_FIELDS = { users: 'users', user_groups: 'user-groups', rule_sets: 'rule-sets' } as const

export type MatchTextField = (typeof MATCH_TEXT_FIELDS)[number]
export type MatchRefField = keyof typeof MATCH_REF_FIELDS

/** Sniffed application protocols offered as suggestions. */
export const SNIFF_PROTOCOLS = ['http', 'tls', 'quic', 'bittorrent', 'dns', 'stun', 'ssh', 'rdp']

function cleanList(v: readonly string[] | undefined, lower = false): string[] {
  if (!v) return []
  const seen = new Set<string>()
  const out: string[] = []
  for (const raw of v) {
    const s = lower ? raw.trim().toLowerCase() : raw.trim()
    if (!s || seen.has(s)) continue
    seen.add(s)
    out.push(s)
  }
  return out
}

/** Removes empty conditions, trims and de-duplicates values. */
export function cleanMatch(m: RouteMatch | null | undefined): RouteMatch {
  const out: RouteMatch = {}
  if (!m) return out
  for (const f of MATCH_TEXT_FIELDS) {
    const lower = f === 'domain' || f === 'domain_suffix' || f === 'domain_keyword' || f === 'geoip' || f === 'geosite' || f === 'protocol'
    const list = cleanList(m[f], lower)
    if (list.length) out[f] = list
  }
  for (const f of Object.keys(MATCH_REF_FIELDS) as MatchRefField[]) {
    const list = cleanList(m[f])
    if (list.length) out[f] = list
  }
  const asn = [...new Set((m.asn ?? []).map((n) => Math.trunc(Number(n))).filter((n) => Number.isFinite(n) && n > 0))]
  if (asn.length) out.asn = asn
  if (m.ip_version === 4 || m.ip_version === 6) out.ip_version = m.ip_version
  if (m.network === 'tcp' || m.network === 'udp') out.network = m.network
  return out
}

export function isMatchEmpty(m: RouteMatch | null | undefined): boolean {
  return Object.keys(cleanMatch(m)).length === 0
}

export interface MatchChip {
  field: keyof RouteMatch
  values: string[]
  /** Resource of id values (users, user groups, rule sets). */
  ref?: string
}

/** Condition chips in a stable order for the rules table. */
export function matchChips(m: RouteMatch | null | undefined): MatchChip[] {
  const c = cleanMatch(m)
  const chips: MatchChip[] = []
  for (const f of MATCH_TEXT_FIELDS) {
    const v = c[f]
    if (v?.length) chips.push({ field: f, values: v })
  }
  if (c.asn?.length) chips.push({ field: 'asn', values: c.asn.map((n) => `AS${n}`) })
  if (c.ip_version) chips.push({ field: 'ip_version', values: [`IPv${c.ip_version}`] })
  if (c.network) chips.push({ field: 'network', values: [c.network.toUpperCase()] })
  for (const [f, ref] of Object.entries(MATCH_REF_FIELDS) as [MatchRefField, string][]) {
    const v = c[f]
    if (v?.length) chips.push({ field: f, values: v, ref })
  }
  return chips
}

const IPV4 = /^(25[0-5]|2[0-4]\d|1?\d?\d)(\.(25[0-5]|2[0-4]\d|1?\d?\d)){3}(\/(3[0-2]|[12]?\d))?$/
const IPV6 = /^[0-9a-fA-F:.]+(\/(12[0-8]|1[01]\d|[1-9]?\d))?$/

function isCidr(v: string): boolean {
  return IPV4.test(v) || (v.includes(':') && IPV6.test(v))
}

function isPortSpec(v: string): boolean {
  const m = /^(\d{1,5})(?:-(\d{1,5}))?$/.exec(v)
  if (!m) return false
  const lo = Number(m[1])
  const hi = m[2] === undefined ? lo : Number(m[2])
  return lo >= 1 && hi <= 65535 && lo <= hi
}

export interface InvalidValue {
  field: keyof RouteMatch
  value: string
}

/** Values the backend would reject (bad CIDR, port spec or regular expression). */
export function invalidMatchValues(m: RouteMatch | null | undefined): InvalidValue[] {
  const c = cleanMatch(m)
  const bad: InvalidValue[] = []
  for (const f of ['ip_cidr', 'source_ip'] as const) {
    for (const v of c[f] ?? []) if (!isCidr(v)) bad.push({ field: f, value: v })
  }
  for (const f of ['port', 'source_port'] as const) {
    for (const v of c[f] ?? []) if (!isPortSpec(v)) bad.push({ field: f, value: v })
  }
  for (const v of c.domain_regex ?? []) {
    try {
      new RegExp(v)
    } catch {
      bad.push({ field: 'domain_regex', value: v })
    }
  }
  return bad
}

// ---------------------------------------------------------------------------
// Action
// ---------------------------------------------------------------------------

export const ACTION_TYPES = [
  'direct',
  'block',
  'outbound',
  'node',
  'chain',
  'egress_ip',
  'interface',
  'balance',
  'failover',
  'dns',
] as const

export type ActionType = (typeof ACTION_TYPES)[number]

/** Keeps only the fields that belong to the action type. */
export function cleanAction(a: RouteAction | null | undefined): RouteAction {
  const type = a?.type || 'direct'
  const out: RouteAction = { type }
  if (!a) return out
  switch (type) {
    case 'outbound':
      if (a.outbound_id) out.outbound_id = a.outbound_id
      break
    case 'node':
      if (a.node_id) out.node_id = a.node_id
      break
    case 'chain':
      if (a.chain_id) out.chain_id = a.chain_id
      break
    case 'egress_ip':
      if (a.egress_ip?.trim()) out.egress_ip = a.egress_ip.trim()
      break
    case 'interface':
      if (a.interface?.trim()) out.interface = a.interface.trim()
      break
    case 'balance':
    case 'failover': {
      const members = cleanList(a.members)
      if (members.length) out.members = members
      if (a.strategy) out.strategy = a.strategy
      break
    }
    case 'dns':
      if (a.dns_policy_id) out.dns_policy_id = a.dns_policy_id
      break
  }
  return out
}

/** Returns an error code when a required target of the action is missing. */
export function actionProblem(a: RouteAction | null | undefined): string | null {
  const c = cleanAction(a)
  switch (c.type) {
    case 'outbound':
      return c.outbound_id ? null : 'outbound_required'
    case 'node':
      return c.node_id ? null : 'node_required'
    case 'chain':
      return c.chain_id ? null : 'chain_required'
    case 'egress_ip':
      return c.egress_ip ? null : 'egress_ip_required'
    case 'interface':
      return c.interface ? null : 'interface_required'
    case 'balance':
      return (c.members?.length ?? 0) >= 2 ? null : 'members_required'
    case 'failover': {
      // Xray: one primary and one fallback
      const n = c.members?.length ?? 0
      return n < 2 ? 'members_required' : n > 2 ? 'failover_two' : null
    }
    case 'dns':
      return c.dns_policy_id ? null : 'dns_policy_required'
    default:
      return (ACTION_TYPES as readonly string[]).includes(c.type) ? null : 'unknown_type'
  }
}

/** The referenced object of an action, for links in summaries. */
export function actionTarget(a: RouteAction | null | undefined): { resource: string; ids: string[] } | { text: string } | null {
  const c = cleanAction(a)
  switch (c.type) {
    case 'outbound':
      return c.outbound_id ? { resource: 'outbounds', ids: [c.outbound_id] } : null
    case 'node':
      return c.node_id ? { resource: 'nodes', ids: [c.node_id] } : null
    case 'chain':
      return c.chain_id ? { resource: 'forward-chains', ids: [c.chain_id] } : null
    case 'balance':
    case 'failover':
      return c.members?.length ? { resource: 'outbounds', ids: c.members } : null
    case 'dns':
      return c.dns_policy_id ? { resource: 'dns-policies', ids: [c.dns_policy_id] } : null
    case 'egress_ip':
      return c.egress_ip ? { text: c.egress_ip } : null
    case 'interface':
      return c.interface ? { text: c.interface } : null
    default:
      return null
  }
}

// ---------------------------------------------------------------------------
// Analysis
// ---------------------------------------------------------------------------

export function issuesByRule(issues: readonly RoutingIssue[] | null | undefined): Map<string, RoutingIssue[]> {
  const map = new Map<string, RoutingIssue[]>()
  for (const i of issues ?? []) {
    if (!i.rule_id) continue
    const list = map.get(i.rule_id) ?? []
    list.push(i)
    map.set(i.rule_id, list)
  }
  return map
}

/** Payload for create/update from the editor state. */
export function rulePayload(r: {
  name: string
  group_name?: string
  enabled: boolean
  priority?: number
  remark?: string
  match: RouteMatch
  action: RouteAction
}): Record<string, unknown> {
  const out: Record<string, unknown> = {
    name: r.name.trim(),
    group_name: (r.group_name ?? '').trim(),
    enabled: r.enabled,
    match: cleanMatch(r.match),
    action: cleanAction(r.action),
    remark: r.remark ?? '',
  }
  if (typeof r.priority === 'number') out.priority = r.priority
  return out
}

// ---------------------------------------------------------------------------
// Compiled preview (GET /routing/preview)
// ---------------------------------------------------------------------------

export interface PreviewRow {
  index: number
  origin: { name: string; scope: string; policy_id?: string; rule_id?: string }
  match: RouteMatch
  /** Outbound / balancer tag, or "block". */
  target: string
  block: boolean
  identities: number
}

export interface PreviewModel {
  rows: PreviewRow[]
  final: string
  issues: RoutingIssue[]
}

function field(o: Record<string, unknown>, ...keys: string[]): unknown {
  for (const k of keys) if (k in o) return o[k]
  return undefined
}

/**
 * Normalises the compiled routing preview. Rows carry `{index, origin, rule}`
 * where the backend serialises the compiled rule without JSON tags
 * (`Match`, `OutboundTag`, `BalancerTag`, `Block`, `Identities`).
 */
export function parseRoutingPreview(raw: unknown): PreviewModel | null {
  if (!raw || typeof raw !== 'object') return null
  const o = raw as Record<string, unknown>
  const rows = field(o, 'rules', 'Rules')
  if (!Array.isArray(rows)) return null
  const out: PreviewRow[] = rows
    .filter((r): r is Record<string, unknown> => !!r && typeof r === 'object')
    .map((r, i) => {
      const origin = (field(r, 'origin', 'Origin') ?? {}) as Record<string, unknown>
      const rule = (field(r, 'rule', 'Rule') ?? {}) as Record<string, unknown>
      const str = (v: unknown) => (typeof v === 'string' ? v : '')
      const block = field(rule, 'block', 'Block') === true
      const ids = field(rule, 'identities', 'Identities')
      const idx = field(r, 'index', 'Index')
      return {
        index: typeof idx === 'number' ? idx : i,
        origin: {
          name: str(field(origin, 'name', 'Name')) || str(field(rule, 'name', 'Name')),
          scope: str(field(origin, 'scope', 'Scope')),
          policy_id: str(field(origin, 'policy_id', 'PolicyID')) || undefined,
          rule_id: str(field(origin, 'rule_id', 'RuleID')) || undefined,
        },
        match: cleanMatch((field(rule, 'match', 'Match') ?? {}) as RouteMatch),
        target: block ? 'block' : str(field(rule, 'balancer_tag', 'BalancerTag')) || str(field(rule, 'outbound_tag', 'OutboundTag')),
        block,
        identities: Array.isArray(ids) ? ids.length : 0,
      }
    })
  const issues = field(o, 'issues', 'Issues')
  return { rows: out, final: typeof o.final === 'string' ? o.final : '', issues: Array.isArray(issues) ? (issues as RoutingIssue[]) : [] }
}

// ---------------------------------------------------------------------------
// Compact rule text: one box for domains, one for IPs (as in Xray's own syntax)
// ---------------------------------------------------------------------------

const splitList = (s: string) =>
  s
    .split(/[\s,，]+/)
    .map((x) => x.trim())
    .filter(Boolean)

/**
 * Domain box ↔ match. `geosite:x`, `full:x` (exact), `keyword:x`, `regexp:x`;
 * a plain name matches the domain and its subdomains.
 */
export function domainsText(m: RouteMatch): string {
  return [
    ...(m.geosite ?? []).map((v) => `geosite:${v}`),
    ...(m.domain ?? []).map((v) => `full:${v}`),
    ...(m.domain_suffix ?? []),
    ...(m.domain_keyword ?? []).map((v) => `keyword:${v}`),
    ...(m.domain_regex ?? []).map((v) => `regexp:${v}`),
  ].join(', ')
}

export function parseDomains(text: string): Pick<RouteMatch, 'geosite' | 'domain' | 'domain_suffix' | 'domain_keyword' | 'domain_regex'> {
  const out = {
    geosite: [] as string[],
    domain: [] as string[],
    domain_suffix: [] as string[],
    domain_keyword: [] as string[],
    domain_regex: [] as string[],
  }
  for (const tok of splitList(text)) {
    const i = tok.indexOf(':')
    const pre = i > 0 ? tok.slice(0, i).toLowerCase() : ''
    const v = i > 0 ? tok.slice(i + 1) : tok
    if (pre === 'geosite') out.geosite.push(v)
    else if (pre === 'full') out.domain.push(v)
    else if (pre === 'keyword') out.domain_keyword.push(v)
    else if (pre === 'regexp') out.domain_regex.push(v)
    else if (pre === 'domain') out.domain_suffix.push(v)
    else out.domain_suffix.push(tok)
  }
  return out
}

/** IP box ↔ match: `geoip:cn`, `as13335` / `asn:13335`, or an address / CIDR. */
export function ipsText(m: RouteMatch): string {
  return [...(m.geoip ?? []).map((v) => `geoip:${v}`), ...(m.asn ?? []).map((v) => `as${v}`), ...(m.ip_cidr ?? [])].join(', ')
}

export function parseIps(text: string): Pick<RouteMatch, 'geoip' | 'asn' | 'ip_cidr'> {
  const out = { geoip: [] as string[], asn: [] as number[], ip_cidr: [] as string[] }
  for (const tok of splitList(text)) {
    const low = tok.toLowerCase()
    const asn = /^(?:asn?:?)(\d+)$/.exec(low)
    if (low.startsWith('geoip:')) out.geoip.push(tok.slice(6))
    else if (asn) out.asn.push(Number(asn[1]))
    else out.ip_cidr.push(tok)
  }
  return out
}

/** A comma separated box ↔ a list. */
export const listText = (v: readonly (string | number)[] | undefined) => (v ?? []).join(', ')
export const parseList = (s: string) => splitList(s)
