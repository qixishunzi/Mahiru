// Registry-driven helpers for the client-side ProxySpec editor (outbounds and
// external nodes). Options are unions over the cores that can use the
// protocol as an outbound.

import type { CapFieldSpec, ProtocolDef, ProtocolRegistry, ProxySpec, SecurityDef, TransportDef } from '@/api/types'

export function outboundProtocols(reg: ProtocolRegistry | null | undefined): ProtocolDef[] {
  return (reg?.protocols ?? []).filter((p) => Object.values(p.cores ?? {}).some((c) => c.outbound))
}

function outboundCores(p: ProtocolDef) {
  return Object.values(p.cores ?? {}).filter((c) => c.outbound)
}

export function outboundTransports(reg: ProtocolRegistry | null | undefined, p: ProtocolDef | null | undefined): TransportDef[] {
  if (!reg || !p) return []
  const ids = new Set(outboundCores(p).flatMap((c) => c.transports ?? []))
  return reg.transports.filter((t) => ids.has(t.id))
}

/** Client security layers carried in ProxySpec.tls (ShadowTLS is a separate wrapper). */
export function outboundSecurities(reg: ProtocolRegistry | null | undefined, p: ProtocolDef | null | undefined): SecurityDef[] {
  if (!reg || !p) return []
  const ids = new Set(outboundCores(p).flatMap((c) => c.securities ?? []))
  return reg.securities.filter((s) => ids.has(s.id) && s.id !== 'shadowtls' && !(p.requires_tls && s.id === 'none'))
}

export function supportsShadowTLS(p: ProtocolDef | null | undefined): boolean {
  return !!p && outboundCores(p).some((c) => (c.securities ?? []).includes('shadowtls'))
}

export function supportsMux(p: ProtocolDef | null | undefined): boolean {
  return !!p && outboundCores(p).some((c) => c.mux)
}

export function supportsUDP(p: ProtocolDef | null | undefined): boolean {
  return !!p && (p.network !== 'tcp' || outboundCores(p).some((c) => c.udp))
}

/** Which credential fields a protocol needs, from its registry `auth`. */
export function authFields(auth: string | null | undefined): ('uuid' | 'password' | 'username' | 'method')[] {
  switch (auth) {
    case 'uuid':
      return ['uuid']
    case 'password':
      return ['password']
    case 'uuid_password':
      return ['uuid', 'password']
    case 'user_pass':
      return ['username', 'password']
    case 'psk':
      return ['method', 'password']
    default:
      return []
  }
}

/**
 * Protocol settings that exist on the client side. Registry setting names map
 * onto ProxySpec keys; `zero_rtt_handshake` is `zero_rtt` and
 * `port_hopping` is the `ports` range on the client.
 */
export const SETTING_TO_SPEC: Record<string, keyof ProxySpec> = {
  flow: 'flow',
  obfs: 'obfs',
  obfs_password: 'obfs_password',
  up_mbps: 'up_mbps',
  down_mbps: 'down_mbps',
  congestion_control: 'congestion_control',
  udp_relay_mode: 'udp_relay_mode',
  zero_rtt_handshake: 'zero_rtt',
  port_hopping: 'ports',
}

export function clientSettings(p: ProtocolDef | null | undefined): (CapFieldSpec & { key: keyof ProxySpec })[] {
  return (p?.settings ?? [])
    .filter((f) => f.name in SETTING_TO_SPEC && f.name !== 'method')
    .map((f) => ({ ...f, key: SETTING_TO_SPEC[f.name]! }))
}

export function emptyProxySpec(protocol = ''): ProxySpec {
  return { protocol, server: '', port: 0, transport: { type: 'raw' }, tls: { type: 'none' }, udp: true }
}

/** Short human summary: "vless://host:443 · ws · reality". */
export function proxySummary(spec: ProxySpec | null | undefined): string {
  if (!spec || !spec.server) return ''
  const scheme = spec.protocol === 'socks' ? 'socks5' : spec.protocol || '?'
  const parts = [`${scheme}://${spec.server}${spec.port ? `:${spec.port}` : ''}`]
  const tr = spec.transport?.type
  if (tr && tr !== 'raw' && tr !== 'tcp') parts.push(tr)
  if (spec.tls?.type && spec.tls.type !== 'none') parts.push(spec.tls.type)
  return parts.join(' · ')
}

/** Random credentials generated in the browser (Web Crypto). */
export function randomUUID(): string {
  return crypto.randomUUID()
}

export function randomSecret(bytes = 16): string {
  const buf = new Uint8Array(bytes)
  crypto.getRandomValues(buf)
  let s = ''
  for (const b of buf) s += String.fromCharCode(b)
  return btoa(s).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}
