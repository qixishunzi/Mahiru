// Pure helpers of the inbound wizard. Every option offered by the wizard is
// derived from the capability registry (GET /capabilities/protocols); nothing
// here hard-codes which protocol supports which transport or security layer.

import type {
  CapFieldSpec,
  CoreSupport,
  ForwardACL,
  Inbound,
  JSONObject,
  ProtocolDef,
  ProtocolRegistry,
  SecurityDef,
  SecuritySpec,
  TransportDef,
  TransportSpec,
} from '@/api/types'

/** Every server runs one embedded Xray; inbounds are compiled for it. */
export const INBOUND_CORE = 'xray'

/** Editable state of the wizard. Secrets are '' unless the admin sets / generates a new value. */
export interface InboundDraft {
  server_id: string | null
  name: string
  protocol: string
  listen: string
  extra_listen: string[]
  port: number
  transport: TransportSpec
  security: SecuritySpec
  settings: Record<string, unknown>
  sniffing: boolean
  enabled: boolean
  allow_anonymous: boolean
  source_acl: { allow: string[]; deny: string[] }
  internal: boolean
  remark: string
  reality_private_key: string
  ss_server_key: string
}

export function emptyDraft(): InboundDraft {
  return {
    server_id: null,
    name: '',
    protocol: '',
    listen: '',
    extra_listen: [],
    port: 0,
    transport: { type: 'raw' },
    security: { type: 'none' },
    settings: {},
    sniffing: true,
    enabled: true,
    allow_anonymous: false,
    source_acl: { allow: [], deny: [] },
    internal: false,
    remark: '',
    reality_private_key: '',
    ss_server_key: '',
  }
}

const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v)) as T

/** "" / "tcp" / "raw" are the same transport (model.TransportSpec.TransportType). */
export function normalizeTransport(type: string | null | undefined): string {
  return !type || type === 'tcp' ? 'raw' : type
}

export function coreSupport(p: ProtocolDef | null | undefined, core: string | null | undefined): CoreSupport | null {
  if (!p || !core) return null
  return p.cores?.[core] ?? null
}

function rank(p: ProtocolDef): number {
  if (p.recommended) return 0
  if (p.discouraged) return 3
  return p.category === 'infra' ? 2 : 1
}

/** Protocols the core can serve as an inbound, recommended first, discouraged last. */
export function inboundProtocols(reg: ProtocolRegistry | null | undefined, core: string | null | undefined): ProtocolDef[] {
  if (!reg || !core) return []
  return reg.protocols
    .filter((p) => coreSupport(p, core)?.inbound)
    .map((p, i) => ({ p, i }))
    .sort((a, b) => rank(a.p) - rank(b.p) || a.i - b.i)
    .map((x) => x.p)
}

export function findProtocol(reg: ProtocolRegistry | null | undefined, id: string | null | undefined): ProtocolDef | null {
  if (!reg || !id) return null
  return reg.protocols.find((p) => p.id === id) ?? null
}

/** Transports allowed for protocol × core (intersection of protocol support and the transport's cores). */
export function allowedTransports(
  reg: ProtocolRegistry | null | undefined,
  protocolId: string | null | undefined,
  core: string | null | undefined,
): TransportDef[] {
  const cs = coreSupport(findProtocol(reg, protocolId), core)
  if (!reg || !cs || !core) return []
  const ids = cs.transports ?? []
  return ids
    .map((id) => reg.transports.find((t) => t.id === id))
    .filter((t): t is TransportDef => !!t && (t.cores ?? []).includes(core))
}

/** Security layers allowed for protocol × core; protocols that require TLS never get "none". */
export function allowedSecurities(
  reg: ProtocolRegistry | null | undefined,
  protocolId: string | null | undefined,
  core: string | null | undefined,
): SecurityDef[] {
  const p = findProtocol(reg, protocolId)
  const cs = coreSupport(p, core)
  if (!reg || !p || !cs || !core) return []
  return (cs.securities ?? [])
    .map((id) => reg.securities.find((s) => s.id === id))
    .filter((s): s is SecurityDef => !!s && (s.cores ?? []).includes(core))
    .filter((s) => !(p.requires_tls && s.id === 'none'))
}

/** Field specs that apply to the given core (`cores` empty = all cores). */
export function fieldsForCore(fields: CapFieldSpec[] | null | undefined, core: string | null | undefined): CapFieldSpec[] {
  return (fields ?? []).filter((f) => !f.cores || f.cores.length === 0 || (!!core && f.cores.includes(core)))
}

/**
 * Socket type the inbound listens on: a UDP transport (QUIC) forces UDP,
 * otherwise the protocol's declared network (tcp, udp or both).
 */
export function listenNetwork(
  reg: ProtocolRegistry | null | undefined,
  protocolId: string | null | undefined,
  transportId: string | null | undefined,
): string {
  const t = reg?.transports.find((x) => x.id === normalizeTransport(transportId))
  if (t?.network === 'udp') return 'udp'
  return findProtocol(reg, protocolId)?.network || 'tcp'
}

// ---------------------------------------------------------------------------
// dotted paths ("reality.dest" lives at security.reality.dest)
// ---------------------------------------------------------------------------

export function getPath(obj: unknown, path: string): unknown {
  let cur: unknown = obj
  for (const key of path.split('.')) {
    if (cur === null || typeof cur !== 'object') return undefined
    cur = (cur as Record<string, unknown>)[key]
  }
  return cur
}

/** Sets a dotted path, creating intermediate objects. Mutates and returns `obj`. */
export function setPath<T extends object>(obj: T, path: string, value: unknown): T {
  const keys = path.split('.')
  let cur = obj as Record<string, unknown>
  keys.slice(0, -1).forEach((k) => {
    const next = cur[k]
    if (next === null || typeof next !== 'object' || Array.isArray(next)) cur[k] = {}
    cur = cur[k] as Record<string, unknown>
  })
  const last = keys[keys.length - 1]!
  if (value === undefined) delete cur[last]
  else cur[last] = value
  return obj
}

/** Default values of field specs as a dotted-path map applied onto a target. */
export function applyDefaults<T extends object>(target: T, fields: CapFieldSpec[]): T {
  for (const f of fields) {
    if (f.default === undefined || f.default === null) continue
    if (getPath(target, f.name) === undefined) setPath(target, f.name, clone(f.default))
  }
  return target
}

/** A fresh transport object for `type` with the registry defaults. */
export function transportFor(reg: ProtocolRegistry | null | undefined, type: string, core: string | null | undefined): TransportSpec {
  const def = reg?.transports.find((t) => t.id === type)
  return applyDefaults<TransportSpec>({ type }, fieldsForCore(def?.fields, core))
}

/** A fresh security object for `type` with the registry defaults. */
export function securityFor(reg: ProtocolRegistry | null | undefined, type: string, core: string | null | undefined): SecuritySpec {
  const def = reg?.securities.find((s) => s.id === type)
  const fields = fieldsForCore(def?.fields, core)
  const sec: SecuritySpec = { type }
  if (fields.some((f) => f.name.startsWith('reality.'))) sec.reality = {}
  return applyDefaults(sec, fields)
}

/** Protocol settings with the registry defaults for this core. */
export function settingsFor(p: ProtocolDef | null | undefined, core: string | null | undefined): Record<string, unknown> {
  return applyDefaults<Record<string, unknown>>({}, fieldsForCore(p?.settings, core))
}

// ---------------------------------------------------------------------------
// validation helpers
// ---------------------------------------------------------------------------

function isBlank(v: unknown): boolean {
  return v === undefined || v === null || v === '' || (Array.isArray(v) && v.length === 0)
}

/** Required registry fields that are empty, as full dotted paths. */
export function missingRequired(fields: CapFieldSpec[], root: object, prefix: string): string[] {
  return fields.filter((f) => f.required && isBlank(getPath(root, f.name))).map((f) => `${prefix}.${f.name}`)
}

/** Compares dotted versions ("1.12.0" vs "v1.11.4"); pre-release suffixes are ignored. */
export function compareVersions(a: string, b: string): number {
  const parse = (v: string) => {
    const s = v.trim().replace(/^v/, '').split(/[-+ ]/)[0] ?? ''
    const parts = s.split('.').map((x) => Number.parseInt(x, 10) || 0)
    return [parts[0] ?? 0, parts[1] ?? 0, parts[2] ?? 0]
  }
  const pa = parse(a)
  const pb = parse(b)
  for (let i = 0; i < 3; i++) {
    if (pa[i]! !== pb[i]!) return pa[i]! < pb[i]! ? -1 : 1
  }
  return 0
}

/** PSK length in bytes of a Shadowsocks 2022 method, derived from its cipher (0 = legacy AEAD). */
export function ss2022KeyLength(method: string | null | undefined): number {
  if (!method || !method.startsWith('2022-')) return 0
  return method.includes('aes-128') ? 16 : 32
}

/** Whether `key` is base64 of exactly `len` bytes. */
export function isBase64Key(key: string, len: number): boolean {
  const s = key.trim()
  if (!/^[A-Za-z0-9+/]+={0,2}$/.test(s) || s.length % 4 !== 0) return false
  const pad = s.endsWith('==') ? 2 : s.endsWith('=') ? 1 : 0
  return (s.length / 4) * 3 - pad === len
}

/** REALITY short ids: even-length hex, at most 16 characters. */
export function isShortId(s: string): boolean {
  return /^[0-9a-fA-F]{0,16}$/.test(s) && s.length % 2 === 0
}

// ---------------------------------------------------------------------------
// draft ↔ API
// ---------------------------------------------------------------------------

function realSecret(v: string | null | undefined): string {
  return v && v !== '******' ? v : ''
}

export function draftFromInbound(ib: Inbound): InboundDraft {
  const acl: ForwardACL = ib.source_acl ?? {}
  const security = clone(ib.security ?? { type: 'none' })
  if (!security.type) security.type = 'none'
  return {
    server_id: ib.server_id || null,
    name: ib.name ?? '',
    protocol: ib.protocol ?? '',
    listen: ib.listen ?? '',
    extra_listen: [...(ib.extra_listen ?? [])],
    port: ib.port ?? 0,
    transport: { ...clone(ib.transport ?? { type: 'raw' }), type: normalizeTransport(ib.transport?.type) },
    security,
    settings: clone(ib.settings ?? {}),
    sniffing: !!ib.sniffing,
    enabled: !!ib.enabled,
    allow_anonymous: !!ib.allow_anonymous,
    source_acl: { allow: [...(acl.allow ?? [])], deny: [...(acl.deny ?? [])] },
    internal: !!ib.internal,
    remark: ib.remark ?? '',
    reality_private_key: '',
    ss_server_key: '',
  }
}

/** Removes empty optional values so omitempty fields are not sent as "" / []. */
function compact<T>(v: T): T {
  if (Array.isArray(v)) return v.map(compact) as T
  if (v && typeof v === 'object') {
    const out: Record<string, unknown> = {}
    for (const [k, x] of Object.entries(v as Record<string, unknown>)) {
      if (x === undefined || x === null || x === '' || (Array.isArray(x) && x.length === 0)) continue
      const c = compact(x)
      if (c && typeof c === 'object' && !Array.isArray(c) && Object.keys(c).length === 0) continue
      out[k] = c
    }
    return out as T
  }
  return v
}

/** Full inbound body (create and preview). Secrets are only included when set. */
export function draftToBody(d: InboundDraft): JSONObject {
  const security = compact(clone(d.security))
  if (security.reality) delete security.reality.public_key // derived by the server at read time
  if (!security.type) security.type = 'none'
  const transport = compact(clone(d.transport))
  transport.type = normalizeTransport(transport.type)
  const body: JSONObject = {
    // the backend places the inbound on the server's embedded Xray
    server_id: d.server_id,
    name: d.name.trim(),
    protocol: d.protocol,
    listen: d.listen.trim(),
    extra_listen: d.extra_listen,
    port: d.port || 0,
    transport,
    security,
    settings: compact(clone(d.settings)),
    sniffing: d.sniffing,
    enabled: d.enabled,
    allow_anonymous: d.allow_anonymous,
    source_acl: { allow: d.source_acl.allow, deny: d.source_acl.deny },
    internal: d.internal,
    remark: d.remark,
  }
  if (realSecret(d.reality_private_key)) body.reality_private_key = d.reality_private_key.trim()
  if (realSecret(d.ss_server_key)) body.ss_server_key = d.ss_server_key.trim()
  return body
}

/** PATCH body: only fields that differ from the original inbound (server_id is immutable). */
export function draftToPatch(d: InboundDraft, original: Inbound): JSONObject {
  const next = draftToBody(d)
  const prev = draftToBody(draftFromInbound(original))
  const out: JSONObject = {}
  for (const [k, v] of Object.entries(next)) {
    if (k === 'server_id') continue
    if (JSON.stringify(v ?? null) !== JSON.stringify(prev[k] ?? null)) out[k] = v
  }
  return out
}
