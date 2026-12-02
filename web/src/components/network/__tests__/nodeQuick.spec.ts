import { describe, expect, it } from 'vitest'
import type { CoreSupport, ProtocolRegistry } from '@/api/types'
import { draftToBody } from '../inboundWizard'
import { matchingPreset, pickTarget, presetDraft, usablePresets } from '../nodeWizard'

const support = (over: Partial<CoreSupport>): CoreSupport => ({
  inbound: true,
  outbound: true,
  transports: ['raw'],
  securities: ['none'],
  user_stats: 'yes',
  user_hot_reload: true,
  user_routing: true,
  user_speed_limit: true,
  user_conn_limit: true,
  device_limit: 'enforced',
  udp: true,
  mux: false,
  vision: false,
  ...over,
})

// The presets and targets of internal/protocol/registry.go on a reduced registry.
const reg: ProtocolRegistry = {
  ss_methods: ['2022-blake3-aes-128-gcm'],
  fingerprints: ['chrome'],
  transports: [
    { id: 'raw', name: 'TCP / RAW', network: 'tcp', cores: ['xray'], fields: null },
    { id: 'ws', name: 'WebSocket', network: 'tcp', cores: ['xray'], fields: [{ name: 'path', type: 'string', default: '/' }] },
  ],
  securities: [
    { id: 'none', name: 'None', cores: ['xray'], fields: null },
    {
      id: 'reality',
      name: 'REALITY',
      cores: ['xray'],
      fields: [
        { name: 'reality.dest', type: 'string', required: true },
        { name: 'reality.server_names', type: 'tags', required: true },
        { name: 'reality.short_ids', type: 'tags' },
        { name: 'fingerprint', type: 'enum', enum: ['chrome'], default: 'chrome' },
      ],
    },
  ],
  protocols: [
    {
      id: 'vless',
      name: 'VLESS',
      category: 'core',
      recommended: true,
      discouraged: false,
      network: 'tcp',
      auth: 'uuid',
      requires_tls: false,
      cores: { xray: support({ transports: ['raw', 'ws'], securities: ['none', 'reality'] }) },
      settings: [{ name: 'flow', type: 'enum', enum: ['', 'xtls-rprx-vision'], default: '' }],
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
      cores: { xray: support({}) },
      settings: [{ name: 'method', type: 'enum', enum: ['aes-128-gcm', '2022-blake3-aes-128-gcm'], default: 'aes-128-gcm', required: true }],
    },
  ],
  presets: [
    { id: 'shadowsocks-2022', protocol: 'shadowsocks', transport: 'raw', security: 'none', settings: { method: '2022-blake3-aes-128-gcm' } },
    { id: 'vless-reality-vision', protocol: 'vless', transport: 'raw', security: 'reality', settings: { flow: 'xtls-rprx-vision' }, recommended: true },
    // not servable: Xray has no such transport for VLESS here
    { id: 'vless-grpc', protocol: 'vless', transport: 'grpc', security: 'reality' },
  ],
  reality_targets: ['www.amd.com', 'www.intel.com', 'www.nvidia.com'],
}

describe('quick node presets', () => {
  it('offers the servable presets, recommended first', () => {
    expect(usablePresets(reg).map((p) => p.id)).toEqual(['vless-reality-vision', 'shadowsocks-2022'])
    expect(usablePresets({ ...reg, presets: undefined })).toEqual([])
    expect(usablePresets(null)).toEqual([])
  })

  it('picks a REALITY target at random, a different one on "pick another"', () => {
    expect(pickTarget(reg.reality_targets, () => 0)).toBe('www.amd.com')
    expect(pickTarget(reg.reality_targets, () => 0.999)).toBe('www.nvidia.com')
    expect(pickTarget(reg.reality_targets, () => 0, 'www.amd.com')).toBe('www.intel.com')
    expect(pickTarget(['only.example'], () => 0, 'only.example')).toBe('only.example')
    expect(pickTarget([], () => 0)).toBe('')
  })

  it('builds a REALITY draft that leaves port and keys to the panel', () => {
    const vless = usablePresets(reg)[0]!
    const d = presetDraft(reg, vless, 'srv_1', 'www.intel.com')
    expect(d).toMatchObject({ server_id: 'srv_1', protocol: 'vless', port: 0, reality_private_key: '', ss_server_key: '' })
    expect(d.transport).toEqual({ type: 'raw' })
    expect(d.security).toEqual({
      type: 'reality',
      fingerprint: 'chrome',
      reality: { dest: 'www.intel.com:443', server_names: ['www.intel.com'] },
    })
    expect(d.settings).toEqual({ flow: 'xtls-rprx-vision' })
    const body = draftToBody(d)
    expect(body.port).toBe(0)
    expect(body).not.toHaveProperty('reality_private_key')
    expect(body.security).toEqual(d.security)
  })

  it('overrides registry defaults with the preset settings', () => {
    const ss = usablePresets(reg)[1]!
    const d = presetDraft(reg, ss, null, 'www.intel.com')
    expect(d.security).toEqual({ type: 'none' })
    expect(d.settings).toEqual({ method: '2022-blake3-aes-128-gcm' })
    expect(d.server_id).toBeNull()
  })

  it('recognises a draft that is still a preset', () => {
    const presets = usablePresets(reg)
    const d = presetDraft(reg, presets[0]!, 'srv_1', 'www.intel.com')
    expect(matchingPreset(presets, d)?.id).toBe('vless-reality-vision')
    expect(matchingPreset(presets, { ...d, port: 443 })?.id).toBe('vless-reality-vision')
    expect(matchingPreset(presets, { ...d, transport: { type: 'ws', path: '/' } })).toBeNull()
    expect(matchingPreset(presets, { ...d, settings: { flow: '' } })).toBeNull()
  })
})
