import { describe, expect, it } from 'vitest'
import { countryFlag, hostPort, protocolFilterValue, protocolName, ratioPair, usagePercent } from '../display'
import { authFields, clientSettings, outboundProtocols, outboundSecurities, outboundTransports, proxySummary, randomSecret, supportsShadowTLS } from '../proxySpec'
import type { CoreSupport, ProtocolDef, ProtocolRegistry } from '@/api/types'

describe('display helpers', () => {
  it('displays SOCKS5 and filters by its stored protocol ID', () => {
    expect(protocolName('socks')).toBe('SOCKS5')
    for (const label of ['SOCKS5', 'socks5', ' socks ']) expect(protocolFilterValue(label)).toBe('socks')
    expect(protocolFilterValue(protocolName('shadowsocks'))).toBe('shadowsocks')
    expect(protocolFilterValue('socks4')).toBe('socks4')
  })
  it('shows socks5 in the outbound summary without altering the proxy spec', () => {
    const spec = { protocol: 'socks', server: 'example.com', port: 1080, transport: { type: 'raw' }, tls: { type: 'none' }, udp: true }
    expect(proxySummary(spec)).toBe('socks5://example.com:1080')
    expect(spec.protocol).toBe('socks')
  })
  it('renders country flags', () => {
    expect(countryFlag('jp')).toBe('🇯🇵')
    expect(countryFlag('US')).toBe('🇺🇸')
    expect(countryFlag('')).toBe('')
    expect(countryFlag('xyz')).toBe('')
    expect(countryFlag(null)).toBe('')
  })
  it('joins host and port', () => {
    expect(hostPort('example.com', 443)).toBe('example.com:443')
    expect(hostPort('2001:db8::1', 443)).toBe('[2001:db8::1]:443')
    expect(hostPort('', 443)).toBe(':443')
    expect(hostPort('', 0)).toBe('')
  })
  it('formats ratio pairs', () => {
    expect(ratioPair(1, 1, 1, 1)).toBe('1×')
    expect(ratioPair(3, 2, 1, 1)).toBe('↑1.5× ↓1×')
  })
  it('computes usage percent', () => {
    expect(usagePercent(50, 200)).toBe(25)
    expect(usagePercent(500, 200)).toBe(100)
    expect(usagePercent(1, 0)).toBeNull()
  })
})

const cs = (over: Partial<CoreSupport>): CoreSupport => ({
  inbound: true,
  outbound: true,
  transports: ['raw'],
  securities: ['none'],
  user_stats: 'yes',
  user_hot_reload: false,
  user_routing: false,
  user_speed_limit: false,
  user_conn_limit: false,
  device_limit: 'none',
  udp: false,
  mux: false,
  vision: false,
  ...over,
})

const proto = (id: string, over: Partial<ProtocolDef>): ProtocolDef => ({
  id,
  name: id,
  category: 'core',
  recommended: false,
  discouraged: false,
  network: 'tcp',
  auth: 'password',
  requires_tls: false,
  cores: {},
  settings: null,
  ...over,
})

const reg: ProtocolRegistry = {
  ss_methods: ['2022-blake3-aes-128-gcm'],
  fingerprints: ['chrome'],
  transports: [
    { id: 'raw', name: 'RAW', network: 'tcp', cores: ['xray', 'sing-box'], fields: null },
    { id: 'ws', name: 'WS', network: 'tcp', cores: ['xray', 'sing-box'], fields: null },
    { id: 'quic', name: 'QUIC', network: 'udp', cores: ['sing-box'], fields: null },
  ],
  securities: [
    { id: 'none', name: 'None', cores: ['xray', 'sing-box'], fields: null },
    { id: 'tls', name: 'TLS', cores: ['xray', 'sing-box'], fields: null },
    { id: 'shadowtls', name: 'ShadowTLS', cores: ['sing-box'], fields: null },
  ],
  protocols: [
    proto('trojan', {
      requires_tls: true,
      cores: { xray: cs({ transports: ['raw'], securities: ['tls'] }), 'sing-box': cs({ transports: ['ws', 'quic'], securities: ['tls'] }) },
    }),
    proto('shadowsocks', {
      auth: 'psk',
      cores: { 'sing-box': cs({ securities: ['none', 'shadowtls'] }) },
      settings: [{ name: 'method', type: 'enum' }],
    }),
    proto('hysteria2', {
      network: 'udp',
      cores: { 'sing-box': cs({ securities: ['tls'] }) },
      settings: [
        { name: 'obfs', type: 'enum', enum: ['', 'salamander'] },
        { name: 'port_hopping', type: 'string' },
        { name: 'ignore_client_bandwidth', type: 'bool' },
        { name: 'zero_rtt_handshake', type: 'bool' },
      ],
    }),
    proto('inbound-only', { cores: { xray: cs({ outbound: false }) } }),
  ],
}

describe('proxy spec registry helpers', () => {
  it('lists outbound capable protocols and unions their transports/securities', () => {
    expect(outboundProtocols(reg).map((p) => p.id)).toEqual(['trojan', 'shadowsocks', 'hysteria2'])
    const trojan = reg.protocols[0]!
    expect(outboundTransports(reg, trojan).map((t) => t.id)).toEqual(['raw', 'ws', 'quic'])
    expect(outboundSecurities(reg, trojan).map((s) => s.id)).toEqual(['tls'])
    const ss = reg.protocols[1]!
    expect(outboundSecurities(reg, ss).map((s) => s.id)).toEqual(['none'])
    expect(supportsShadowTLS(ss)).toBe(true)
    expect(supportsShadowTLS(trojan)).toBe(false)
  })
  it('maps registry settings onto client spec keys', () => {
    const hy2 = reg.protocols[2]!
    expect(clientSettings(hy2).map((f) => [f.name, f.key])).toEqual([
      ['obfs', 'obfs'],
      ['port_hopping', 'ports'],
      ['zero_rtt_handshake', 'zero_rtt'],
    ])
    expect(clientSettings(reg.protocols[1]!)).toEqual([])
  })
  it('derives credential fields from the auth kind', () => {
    expect(authFields('uuid_password')).toEqual(['uuid', 'password'])
    expect(authFields('psk')).toEqual(['method', 'password'])
    expect(authFields('user_pass')).toEqual(['username', 'password'])
    expect(authFields('key')).toEqual([])
  })
  it('summarises a spec and generates secrets', () => {
    expect(
      proxySummary({ protocol: 'vless', server: 'a.com', port: 443, transport: { type: 'ws' }, tls: { type: 'reality' }, udp: true }),
    ).toBe('vless://a.com:443 · ws · reality')
    expect(proxySummary(null)).toBe('')
    const s = randomSecret(16)
    expect(s).toMatch(/^[A-Za-z0-9_-]{22}$/)
  })
})
