import { describe, expect, it } from 'vitest'
import type { CoreSupport, Inbound, ProtocolRegistry } from '@/api/types'
import {
  allowedSecurities,
  allowedTransports,
  compareVersions,
  draftFromInbound,
  draftToBody,
  draftToPatch,
  emptyDraft,
  fieldsForCore,
  getPath,
  inboundProtocols,
  isBase64Key,
  isShortId,
  listenNetwork,
  missingRequired,
  securityFor,
  setPath,
  settingsFor,
  ss2022KeyLength,
  transportFor,
} from '../inboundWizard'

const support = (over: Partial<CoreSupport>): CoreSupport => ({
  inbound: true,
  outbound: true,
  transports: ['raw'],
  securities: ['none'],
  user_stats: 'yes',
  user_hot_reload: true,
  user_routing: true,
  user_speed_limit: false,
  user_conn_limit: false,
  device_limit: 'none',
  udp: true,
  mux: false,
  vision: false,
  ...over,
})

// A reduced registry with the same shape as internal/protocol/registry.go.
const reg: ProtocolRegistry = {
  ss_methods: ['aes-128-gcm', '2022-blake3-aes-128-gcm', '2022-blake3-aes-256-gcm'],
  fingerprints: ['chrome', 'firefox'],
  transports: [
    { id: 'raw', name: 'TCP / RAW', network: 'tcp', cores: ['xray', 'sing-box'], fields: null },
    { id: 'ws', name: 'WebSocket', network: 'tcp', cores: ['xray', 'sing-box'], fields: [{ name: 'path', type: 'string', default: '/' }] },
    { id: 'xhttp', name: 'XHTTP', network: 'tcp', cores: ['xray'], fields: [{ name: 'mode', type: 'enum', enum: ['auto'], default: 'auto' }] },
    { id: 'quic', name: 'QUIC', network: 'udp', cores: ['sing-box'], fields: null },
  ],
  securities: [
    { id: 'none', name: 'None', cores: ['xray', 'sing-box'], fields: null },
    {
      id: 'tls',
      name: 'TLS',
      cores: ['xray', 'sing-box'],
      fields: [
        { name: 'certificate_id', type: 'string', required: true },
        { name: 'min_version', type: 'enum', enum: ['1.2', '1.3'], default: '1.2' },
      ],
    },
    {
      id: 'reality',
      name: 'REALITY',
      cores: ['xray', 'sing-box'],
      fields: [
        { name: 'reality.dest', type: 'string', required: true },
        { name: 'reality.server_names', type: 'tags', required: true },
        { name: 'fingerprint', type: 'enum', enum: ['chrome'], default: 'chrome' },
      ],
    },
    { id: 'shadowtls', name: 'ShadowTLS v3', cores: ['sing-box'], fields: [{ name: 'sni', type: 'string', required: true }] },
  ],
  protocols: [
    {
      id: 'vmess',
      name: 'VMess',
      category: 'compat',
      recommended: false,
      discouraged: true,
      network: 'tcp',
      auth: 'uuid',
      requires_tls: false,
      cores: { xray: support({ transports: ['raw', 'ws'], securities: ['none', 'tls'] }) },
      settings: [{ name: 'multiplex', type: 'bool', cores: ['sing-box'] }],
    },
    {
      id: 'vless',
      name: 'VLESS',
      category: 'core',
      recommended: true,
      discouraged: false,
      network: 'tcp',
      auth: 'uuid',
      requires_tls: false,
      cores: {
        xray: support({ transports: ['raw', 'ws', 'xhttp'], securities: ['none', 'tls', 'reality'] }),
        'sing-box': support({ transports: ['raw', 'ws', 'quic', 'xhttp'], securities: ['none', 'tls', 'reality'] }),
      },
      settings: [
        { name: 'flow', type: 'enum', enum: ['', 'xtls-rprx-vision'], default: '' },
        { name: 'multiplex', type: 'bool', cores: ['sing-box'] },
      ],
    },
    {
      id: 'trojan',
      name: 'Trojan',
      category: 'core',
      recommended: true,
      discouraged: false,
      network: 'tcp',
      auth: 'password',
      requires_tls: true,
      cores: { xray: support({ transports: ['raw'], securities: ['none', 'tls', 'reality'] }) },
      settings: null,
    },
    {
      id: 'shadowsocks',
      name: 'Shadowsocks',
      category: 'core',
      recommended: true,
      discouraged: false,
      network: 'both',
      auth: 'psk',
      requires_tls: false,
      cores: { 'sing-box': support({ transports: ['raw'], securities: ['none', 'shadowtls'] }) },
      settings: [{ name: 'method', type: 'enum', enum: ['2022-blake3-aes-128-gcm'], default: '2022-blake3-aes-128-gcm', required: true }],
    },
    {
      id: 'hysteria2',
      name: 'Hysteria 2',
      category: 'core',
      recommended: true,
      discouraged: false,
      network: 'udp',
      auth: 'password',
      requires_tls: true,
      cores: { 'sing-box': support({ transports: ['raw'], securities: ['tls'] }), xray: support({ inbound: false }) },
      settings: null,
    },
    {
      id: 'socks',
      name: 'SOCKS5',
      category: 'infra',
      recommended: false,
      discouraged: false,
      network: 'both',
      auth: 'user_pass',
      requires_tls: false,
      cores: { xray: support({}) },
      settings: [{ name: 'udp', type: 'bool', default: true }],
    },
  ],
}

describe('registry filtering', () => {
  it('lists only protocols the core serves as inbound, recommended first and discouraged last', () => {
    expect(inboundProtocols(reg, 'xray').map((p) => p.id)).toEqual(['vless', 'trojan', 'socks', 'vmess'])
    expect(inboundProtocols(reg, 'sing-box').map((p) => p.id)).toEqual(['vless', 'shadowsocks', 'hysteria2'])
    expect(inboundProtocols(reg, null)).toEqual([])
    expect(inboundProtocols(null, 'xray')).toEqual([])
  })

  it('intersects protocol transports with the transport cores', () => {
    expect(allowedTransports(reg, 'vless', 'xray').map((t) => t.id)).toEqual(['raw', 'ws', 'xhttp'])
    // xhttp is declared for sing-box by the protocol fixture but the transport itself is Xray-only
    expect(allowedTransports(reg, 'vless', 'sing-box').map((t) => t.id)).toEqual(['raw', 'ws', 'quic'])
    expect(allowedTransports(reg, 'hysteria2', 'xray').map((t) => t.id)).toEqual(['raw'])
    expect(allowedTransports(reg, 'unknown', 'xray')).toEqual([])
  })

  it('drops "none" for protocols that require TLS and respects security cores', () => {
    expect(allowedSecurities(reg, 'trojan', 'xray').map((s) => s.id)).toEqual(['tls', 'reality'])
    expect(allowedSecurities(reg, 'vless', 'xray').map((s) => s.id)).toEqual(['none', 'tls', 'reality'])
    expect(allowedSecurities(reg, 'shadowsocks', 'sing-box').map((s) => s.id)).toEqual(['none', 'shadowtls'])
  })

  it('filters field specs by core', () => {
    const vless = reg.protocols.find((p) => p.id === 'vless')!
    expect(fieldsForCore(vless.settings, 'xray').map((f) => f.name)).toEqual(['flow'])
    expect(fieldsForCore(vless.settings, 'sing-box').map((f) => f.name)).toEqual(['flow', 'multiplex'])
    expect(fieldsForCore(null, 'xray')).toEqual([])
  })

  it('derives the listen network from the transport and protocol', () => {
    expect(listenNetwork(reg, 'vless', 'raw')).toBe('tcp')
    expect(listenNetwork(reg, 'vless', 'quic')).toBe('udp')
    expect(listenNetwork(reg, 'shadowsocks', 'raw')).toBe('both')
    expect(listenNetwork(reg, 'hysteria2', '')).toBe('udp')
  })
})

describe('defaults and dotted paths', () => {
  it('builds transports, securities and settings with registry defaults', () => {
    expect(transportFor(reg, 'ws', 'xray')).toEqual({ type: 'ws', path: '/' })
    expect(securityFor(reg, 'tls', 'xray')).toEqual({ type: 'tls', min_version: '1.2' })
    expect(securityFor(reg, 'reality', 'xray')).toEqual({ type: 'reality', reality: {}, fingerprint: 'chrome' })
    expect(settingsFor(reg.protocols.find((p) => p.id === 'shadowsocks'), 'sing-box')).toEqual({
      method: '2022-blake3-aes-128-gcm',
    })
    expect(settingsFor(reg.protocols.find((p) => p.id === 'socks'), 'xray')).toEqual({ udp: true })
  })

  it('reads and writes dotted paths', () => {
    const o: Record<string, unknown> = { type: 'reality' }
    setPath(o, 'reality.dest', 'www.example.com:443')
    setPath(o, 'reality.server_names', ['www.example.com'])
    expect(getPath(o, 'reality.dest')).toBe('www.example.com:443')
    expect(o).toEqual({ type: 'reality', reality: { dest: 'www.example.com:443', server_names: ['www.example.com'] } })
    setPath(o, 'reality.dest', undefined)
    expect(getPath(o, 'reality.dest')).toBeUndefined()
    expect(getPath(o, 'missing.deep.path')).toBeUndefined()
  })

  it('reports missing required fields with full paths', () => {
    const tls = reg.securities.find((s) => s.id === 'tls')!
    expect(missingRequired(tls.fields ?? [], { type: 'tls' }, 'security')).toEqual(['security.certificate_id'])
    const reality = reg.securities.find((s) => s.id === 'reality')!
    expect(missingRequired(reality.fields ?? [], { reality: { dest: 'a:443', server_names: [] } }, 'security')).toEqual([
      'security.reality.server_names',
    ])
  })
})

describe('validation helpers', () => {
  it('compares versions like the backend', () => {
    expect(compareVersions('1.12.0', '1.12.0')).toBe(0)
    expect(compareVersions('v1.11.4', '1.12.0')).toBe(-1)
    expect(compareVersions('1.12.1-beta.1', '1.12.0')).toBe(1)
    expect(compareVersions('25.1', '25.1.0')).toBe(0)
  })

  it('derives SS 2022 key lengths and validates base64 keys', () => {
    expect(ss2022KeyLength('2022-blake3-aes-128-gcm')).toBe(16)
    expect(ss2022KeyLength('2022-blake3-aes-256-gcm')).toBe(32)
    expect(ss2022KeyLength('2022-blake3-chacha20-poly1305')).toBe(32)
    expect(ss2022KeyLength('aes-128-gcm')).toBe(0)
    expect(isBase64Key('AAAAAAAAAAAAAAAAAAAAAA==', 16)).toBe(true)
    expect(isBase64Key('AAAAAAAAAAAAAAAAAAAAAA==', 32)).toBe(false)
    expect(isBase64Key('not base64!', 16)).toBe(false)
  })

  it('validates REALITY short ids', () => {
    expect(isShortId('')).toBe(true)
    expect(isShortId('6ba85179e30d4fc2')).toBe(true)
    expect(isShortId('abc')).toBe(false)
    expect(isShortId('zz')).toBe(false)
    expect(isShortId('00112233445566778899')).toBe(false)
  })
})

describe('draft <-> API', () => {
  const inbound: Inbound = {
    id: 'inb_1',
    created_at: '2026-11-30T00:00:00Z',
    updated_at: '2026-11-30T00:00:00Z',
    server_id: 'srv_1',
    core_instance_id: 'cor_1',
    name: 'Tokyo VLESS',
    tag: 'in-abcde',
    protocol: 'vless',
    listen: '',
    extra_listen: null,
    port: 443,
    transport: { type: 'tcp' },
    security: { type: 'reality', reality: { dest: 'www.example.com:443', server_names: ['www.example.com'], public_key: 'PUB' } },
    settings: { flow: 'xtls-rprx-vision' },
    reality_private_key: '******',
    ss_server_key: '',
    sniffing: true,
    enabled: true,
    allow_anonymous: false,
    source_acl: {},
    internal: false,
    remark: '',
  }

  it('loads an inbound without exposing masked secrets', () => {
    const d = draftFromInbound(inbound)
    expect(d.transport.type).toBe('raw')
    expect(d.reality_private_key).toBe('')
    expect(d.extra_listen).toEqual([])
    expect(d.source_acl).toEqual({ allow: [], deny: [] })
  })

  it('builds a create body without empty values or derived keys', () => {
    const d = emptyDraft()
    d.server_id = 'srv_1'
    d.name = ' n '
    d.protocol = 'vless'
    d.security = { type: 'reality', reality: { dest: 'a.com:443', server_names: ['a.com'], short_ids: [], public_key: 'PUB' } }
    d.settings = { flow: '' }
    const body = draftToBody(d)
    expect(body.name).toBe('n')
    // the server's embedded Xray is implicit
    expect('core_instance_id' in body).toBe(false)
    expect(body.server_id).toBe('srv_1')
    expect(body.security).toEqual({ type: 'reality', reality: { dest: 'a.com:443', server_names: ['a.com'] } })
    expect(body.settings).toEqual({})
    expect('reality_private_key' in body).toBe(false)
    d.reality_private_key = 'PRIVATE'
    expect(draftToBody(d).reality_private_key).toBe('PRIVATE')
  })

  it('patches only changed fields and never the immutable server', () => {
    const d = draftFromInbound(inbound)
    expect(draftToPatch(d, inbound)).toEqual({})
    d.port = 8443
    d.server_id = 'srv_other'
    d.settings = {}
    const patch = draftToPatch(d, inbound)
    expect(patch).toEqual({ port: 8443, settings: {} })
    d.reality_private_key = 'NEWKEY'
    expect(draftToPatch(d, inbound).reality_private_key).toBe('NEWKEY')
  })
})
