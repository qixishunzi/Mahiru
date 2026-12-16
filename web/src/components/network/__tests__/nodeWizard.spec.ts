import { describe, expect, it } from 'vitest'
import type { Node, RealityCandidate } from '@/api/types'
import { NODE_STEPS, bestOwnTarget, emptyNodeDraft, nodeDraftFromNode, nodePatch, nodeStepForField, suggestName, validHost } from '../nodeWizard'

const idx = (s: (typeof NODE_STEPS)[number]) => NODE_STEPS.indexOf(s)

describe('node wizard', () => {
  it('maps backend error fields to wizard steps', () => {
    expect(nodeStepForField('server_id')).toBe(idx('server'))
    expect(nodeStepForField('protocol')).toBe(idx('protocol'))
    expect(nodeStepForField('transport.path')).toBe(idx('security'))
    expect(nodeStepForField('security.reality.dest')).toBe(idx('security'))
    expect(nodeStepForField('reality_private_key')).toBe(idx('security'))
    expect(nodeStepForField('port')).toBe(idx('port'))
    expect(nodeStepForField('source_acl.allow[0]')).toBe(idx('port'))
    expect(nodeStepForField('settings.method')).toBe(idx('port'))
    expect(nodeStepForField('name')).toBe(idx('node'))
    expect(nodeStepForField('region')).toBe(idx('node'))
    expect(nodeStepForField('ratio_up_den')).toBe(idx('node'))
  })

  it('starts from the server region and the backend node defaults', () => {
    const d = emptyNodeDraft({ region: 'Tokyo', country_code: 'JP' })
    expect(d).toMatchObject({ region: 'Tokyo', country_code: 'JP', ratio_up_num: 1, ratio_up_den: 1, visible: true, tags: [] })
    expect(emptyNodeDraft(null).region).toBe('')
  })

  it('patches only what changed', () => {
    const base = emptyNodeDraft({ region: 'Tokyo', country_code: 'JP' })
    expect(nodePatch({ ...base }, base)).toEqual({})
    const named = { ...base, name: 'Tokyo VLESS' }
    expect(nodePatch(named, { ...base, name: 'Tokyo VLESS' })).toEqual({})
    const d = { ...named, tags: ['premium'], ratio_down_num: 3, ratio_down_den: 2, country_code: 'jp ' }
    expect(nodePatch(d, named)).toEqual({ tags: ['premium'], ratio_down_num: 3, ratio_down_den: 2 })
    expect(nodePatch({ ...named, host: ' ddns.example.com ' }, named)).toEqual({ host: 'ddns.example.com' })
  })

  it('loads a node', () => {
    const n = {
      id: 'nod_1',
      name: 'A',
      host: 'ddns.example.com',
      region: 'R',
      country_code: 'US',
      tags: null,
      ratio_up_num: 0,
      ratio_up_den: 0,
      ratio_down_num: 2,
      ratio_down_den: 1,
      sort: 5,
      visible: false,
      remark: 'x',
    } as unknown as Node
    expect(nodeDraftFromNode(n)).toEqual({
      name: 'A',
      host: 'ddns.example.com',
      port: 0,
      share_overrides: {},
      region: 'R',
      country_code: 'US',
      tags: [],
      ratio_up_num: 1,
      ratio_up_den: 1,
      ratio_down_num: 2,
      ratio_down_den: 1,
      sort: 5,
      visible: false,
      remark: 'x',
    })
  })

  it('preserves explicit 0x free ratio when denominator is positive', () => {
    const n = {
      id: 'nod_free',
      name: 'Free',
      ratio_up_num: 0,
      ratio_up_den: 1,
      ratio_down_num: 0,
      ratio_down_den: 1,
    } as unknown as Node
    expect(nodeDraftFromNode(n)).toMatchObject({
      ratio_up_num: 0,
      ratio_up_den: 1,
      ratio_down_num: 0,
      ratio_down_den: 1,
    })
  })

  it('suggests a readable name', () => {
    expect(suggestName({ region: 'Tokyo', protocol: 'VLESS', security: 'REALITY' })).toBe('Tokyo VLESS REALITY')
    expect(suggestName({ server: 'srv-a', protocol: 'Shadowsocks', security: 'None' })).toBe('srv-a Shadowsocks')
    expect(suggestName({ server: 'HK 45', protocol: 'VLESS', transport: 'XHTTP', security: 'REALITY' })).toBe('HK 45 VLESS XHTTP REALITY')
    expect(suggestName({})).toBe('')
  })

  it('accepts IPs and domain names as a connect address (same rule as the backend)', () => {
    for (const h of ['1.2.3.4', '2001:db8::1', 'node.example.com', 'my-home.ddns.net', 'localhost']) expect(validHost(h), h).toBe(true)
    for (const h of [
      'https://example.com',
      'example.com:443',
      'example.com/path',
      'exa mple.com',
      '-bad.example.com',
      'example..com',
      '1.2.3.999',
      '[2001:db8::1]',
    ])
      expect(validHost(h), h).toBe(false)
  })
})

describe('bestOwnTarget', () => {
  const c = (domain: string, o: Partial<RealityCandidate> = {}): RealityCandidate => ({
    domain,
    source: 'dns',
    ok: true,
    tls13: true,
    h2: true,
    latency_ms: 50,
    ips: null,
    self: false,
    ...o,
  })
  it('prefers HTTP/2, then this server, then the fastest', () => {
    expect(bestOwnTarget([c('a.x', { h2: false, latency_ms: 1 }), c('b.x', { latency_ms: 90 }), c('c.x', { latency_ms: 20 })], 0)).toBe('c.x')
    expect(bestOwnTarget([c('fast.x', { latency_ms: 5 }), c('self.x', { self: true, latency_ms: 80 })], 30000)).toBe('self.x')
  })
  it('skips unusable ones and a self target on port 443', () => {
    expect(bestOwnTarget([c('bad.x', { ok: false }), c('self.x', { self: true })], 443)).toBeNull()
    expect(bestOwnTarget([c('self.x', { self: true }), c('cdn.x', { latency_ms: 200 })], 443)).toBe('cdn.x')
    expect(bestOwnTarget(null, 0)).toBeNull()
  })
})
