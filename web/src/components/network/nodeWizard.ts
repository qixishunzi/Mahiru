// Pure helpers of the "new node" wizard. A node offered to users is the
// direct node the backend creates together with an inbound, so the wizard
// edits both: the inbound (server, protocol, transport, security, port) and
// the node fields users see (name, region, tags, ratio…).
//
// The wizard has two modes: quick (a preset from the registry, only a server
// and a name to fill in) and step by step. Both edit the same draft, so
// switching from quick to step by step keeps what the preset chose.
import type { JSONObject, Node, PresetDef, ProtocolRegistry, RealityCandidate } from '@/api/types'
import {
  INBOUND_CORE,
  allowedSecurities,
  allowedTransports,
  emptyDraft,
  findProtocol,
  securityFor,
  setPath,
  settingsFor,
  transportFor,
  type InboundDraft,
} from './inboundWizard'

export type WizardMode = 'quick' | 'pro'

export const NODE_STEPS = ['server', 'protocol', 'security', 'port', 'node'] as const
export type NodeStep = (typeof NODE_STEPS)[number]

const INBOUND_HEADS: Record<string, NodeStep> = {
  server_id: 'server',
  core_instance_id: 'server',
  protocol: 'protocol',
  transport: 'security',
  security: 'security',
  reality_private_key: 'security',
  listen: 'port',
  extra_listen: 'port',
  port: 'port',
  source_acl: 'port',
  allow_anonymous: 'port',
  sniffing: 'port',
  enabled: 'port',
  internal: 'port',
  settings: 'port',
  ss_server_key: 'port',
}

/** Wizard step of a backend error field ("security.reality.dest", "settings.flow", "region"…). */
export function nodeStepForField(field: string): number {
  const head = field.replace(/\[\d+\]/g, '').split('.')[0] ?? ''
  return NODE_STEPS.indexOf(INBOUND_HEADS[head] ?? 'node')
}

/** Node fields edited by the wizard (everything else keeps the backend defaults). */
export interface NodeDraft {
  name: string
  /** connect address clients use (IP, domain or DDNS name); empty: the server's address */
  host: string
  /** port clients dial (0 = the inbound's port); with an external TLS front, the front's port */
  port: number
  /** sni / host / path for clients; tls: "external" when TLS is terminated in front of the inbound */
  share_overrides: JSONObject
  region: string
  country_code: string
  tags: string[]
  ratio_up_num: number
  ratio_up_den: number
  ratio_down_num: number
  ratio_down_den: number
  sort: number
  visible: boolean
  remark: string
}

/** Defaults of a new direct node (internal/inbound afterSave): region of the server, 1× ratio, visible. */
export function emptyNodeDraft(server?: { region?: string; country_code?: string } | null): NodeDraft {
  return {
    name: '',
    host: '',
    port: 0,
    share_overrides: {},
    region: server?.region ?? '',
    country_code: server?.country_code ?? '',
    tags: [],
    ratio_up_num: 1,
    ratio_up_den: 1,
    ratio_down_num: 1,
    ratio_down_den: 1,
    sort: 0,
    visible: true,
    remark: '',
  }
}

export function nodeDraftFromNode(n: Node): NodeDraft {
  return {
    name: n.name ?? '',
    host: n.host ?? '',
    port: n.port ?? 0,
    share_overrides: { ...(n.share_overrides ?? {}) },
    region: n.region ?? '',
    country_code: n.country_code ?? '',
    tags: [...(n.tags ?? [])],
    ratio_up_num: n.ratio_up_den ? (n.ratio_up_num ?? 1) : 1,
    ratio_up_den: n.ratio_up_den || 1,
    ratio_down_num: n.ratio_down_den ? (n.ratio_down_num ?? 1) : 1,
    ratio_down_den: n.ratio_down_den || 1,
    sort: n.sort ?? 0,
    visible: n.visible !== false,
    remark: n.remark ?? '',
  }
}

/**
 * PATCH body for the node: the fields that differ from `base` (the node as
 * created by the backend, or as loaded for editing). Names are trimmed and
 * country codes upper-cased.
 */
export function nodePatch(d: NodeDraft, base: NodeDraft): JSONObject {
  const next: NodeDraft = {
    ...d,
    name: d.name.trim(),
    host: d.host.trim(),
    region: d.region.trim(),
    country_code: d.country_code.trim().toUpperCase(),
  }
  const out: JSONObject = {}
  for (const k of Object.keys(next) as (keyof NodeDraft)[]) {
    if (JSON.stringify(next[k]) !== JSON.stringify(base[k])) out[k] = next[k]
  }
  return out
}

/** Suggested node name, e.g. "Tokyo VLESS REALITY" or "Tokyo VLESS XHTTP REALITY". */
export function suggestName(parts: {
  region?: string
  server?: string
  protocol?: string
  transport?: string
  security?: string
}): string {
  const place = parts.region || parts.server || ''
  const sec = parts.security && parts.security.toLowerCase() !== 'none' ? parts.security : ''
  return [place, parts.protocol, parts.transport, sec].filter(Boolean).join(' ').trim()
}

// ---------------------------------------------------------------------------
// quick mode
// ---------------------------------------------------------------------------

/** Registry presets the embedded Xray can serve as they are, recommended first. */
export function usablePresets(reg: ProtocolRegistry | null | undefined): PresetDef[] {
  if (!reg) return []
  return (reg.presets ?? [])
    .filter(
      (p) =>
        allowedTransports(reg, p.protocol, INBOUND_CORE).some((x) => x.id === p.transport) &&
        allowedSecurities(reg, p.protocol, INBOUND_CORE).some((x) => x.id === p.security),
    )
    .map((p, i) => ({ p, i }))
    .sort((a, b) => Number(!!b.p.recommended) - Number(!!a.p.recommended) || a.i - b.i)
    .map((x) => x.p)
}

/** A REALITY target site, picked at random so nodes do not all share one. */
export function pickTarget(targets: readonly string[] | null | undefined, rand: () => number = Math.random, not = ''): string {
  const list = (targets ?? []).filter((x) => x && x !== not)
  if (!list.length) return not
  return list[Math.min(list.length - 1, Math.floor(rand() * list.length))]!
}

/**
 * The admin's own domain a new REALITY node uses by default: a usable one
 * (TLS 1.3 from the server), HTTP/2 first, then one resolving to this very
 * server (same IP as the SNI looks most natural) unless the inbound is on
 * 443 there too (it would loop back to itself), then the fastest. Null when
 * none works, so the node keeps a large site.
 */
export function bestOwnTarget(rows: readonly RealityCandidate[] | null | undefined, port: number): string | null {
  const ok = (rows ?? []).filter((c) => c.ok && !(c.self && port === 443))
  ok.sort((a, b) => Number(b.h2) - Number(a.h2) || Number(b.self) - Number(a.self) || a.latency_ms - b.latency_ms)
  return ok[0]?.domain ?? null
}

/**
 * Inbound draft of a preset: the registry defaults, the preset's protocol,
 * transport, security and settings, and for REALITY the target site. The
 * port stays 0 and the keys empty: the panel picks a free random port in the
 * server's range and generates keys and the short id when it saves.
 */
export function presetDraft(
  reg: ProtocolRegistry | null | undefined,
  preset: PresetDef,
  serverId: string | null,
  target: string,
): InboundDraft {
  const d = emptyDraft()
  d.server_id = serverId
  d.protocol = preset.protocol
  d.transport = { ...transportFor(reg, preset.transport, INBOUND_CORE), ...(preset.transport_settings ?? {}) }
  d.security = securityFor(reg, preset.security, INBOUND_CORE)
  d.settings = { ...settingsFor(findProtocol(reg, preset.protocol), INBOUND_CORE), ...(preset.settings ?? {}) }
  if (preset.security === 'reality' && target) {
    setPath(d.security, 'reality.dest', `${target}:443`)
    setPath(d.security, 'reality.server_names', [target])
  }
  return d
}

/** The preset a draft still matches (protocol, transport, security and the preset's settings). */
export function matchingPreset(presets: readonly PresetDef[], d: InboundDraft): PresetDef | null {
  return (
    presets.find(
      (p) =>
        p.protocol === d.protocol &&
        p.transport === (d.transport.type || 'raw') &&
        p.security === (d.security.type || 'none') &&
        Object.entries(p.settings ?? {}).every(([k, v]) => JSON.stringify(d.settings[k]) === JSON.stringify(v)),
    ) ?? null
  )
}

/** Mirrors internal/node ValidHost: an IP address (IPv6 without brackets) or a DNS name, e.g. a DDNS domain. */
export function validHost(h: string): boolean {
  const s = h.trim()
  if (/^(\d{1,3})(\.\d{1,3}){3}$/.test(s)) return s.split('.').every((p) => Number(p) <= 255)
  if (s.includes(':')) return /^[0-9a-fA-F:.]+$/.test(s) && s.split('::').length <= 2
  if (s.length > 253 || s.endsWith('.')) return false
  const labels = s.split('.')
  if (!labels.every((l) => /^[A-Za-z0-9_](?:[A-Za-z0-9_-]{0,61}[A-Za-z0-9_])?$/.test(l))) return false
  return !/^\d+$/.test(labels[labels.length - 1] ?? '')
}

/**
 * The connect address as typed: "host", "host:port", "[IPv6]:port" or ":port"
 * (a bare IPv6 address has no port). port 0 = the inbound's own port. null
 * when a port is given but is not 1-65535.
 */
export function splitConnect(text: string): { host: string; port: number } | null {
  const s = text.trim()
  let host = s
  let port: string | undefined
  const v6 = /^\[([^\]]*)\](?::(.*))?$/.exec(s)
  if (v6) {
    host = v6[1] ?? ''
    port = v6[2]
  } else if (s.split(':').length === 2) {
    ;[host, port] = s.split(':') as [string, string]
  }
  if (port === undefined) return { host: host.trim(), port: 0 }
  if (!/^\d{1,5}$/.test(port) || Number(port) < 1 || Number(port) > 65535) return null
  return { host: host.trim(), port: Number(port) }
}

/** The connect address as shown: host, plus ":port" when the node has its own port. */
export function joinConnect(host: string, port: number): string {
  if (!port) return host
  return `${host.includes(':') ? `[${host}]` : host}:${port}`
}

/** Transports that can sit behind a TLS-terminating front (reverse proxy, CDN, tunnel). */
export const FRONTABLE_TRANSPORTS = ['ws', 'httpupgrade', 'xhttp', 'grpc']
