import { describe, expect, it } from 'vitest'
import type { TopologyEdge, TopologyNode } from '@/api/types'
import { dashArray, edgeLine, edgeTarget, layoutTopology } from '../topology'

const node = (id: string, kind: string): TopologyNode => ({
  id,
  kind,
  name: id,
  status: 'online',
  region: '',
  cpu: 0,
  mem_pct: 0,
  rx_rate: 0,
  tx_rate: 0,
})
const edge = (id: string, from: string, to: string, kind = 'chain'): TopologyEdge => ({
  id,
  from,
  to,
  kind,
  ref_id: `ref_${id}`,
  healthy: true,
  latency_ms: 10,
})

describe('global topology layout', () => {
  it('places entries left, servers in the middle and external exits right', () => {
    const pos = layoutTopology(
      [node('ext', 'external'), node('s1', 'server'), node('entry', 'chain_entry'), node('s2', 'server')],
      [edge('a', 'entry', 's1'), edge('b', 's1', 's2'), edge('c', 's2', 'ext', 'landing')],
      { x: 100, y: 50 },
    )
    expect(pos.get('entry')!.x).toBe(0)
    expect(pos.get('s1')!.x).toBe(100)
    expect(pos.get('s2')!.x).toBe(200)
    expect(pos.get('ext')!.x).toBe(300)
  })

  it('ignores dangling and self edges and survives cycles', () => {
    const pos = layoutTopology(
      [node('a', 'server'), node('b', 'server')],
      [edge('x', 'a', 'missing'), edge('y', 'a', 'a'), edge('p', 'a', 'b', 'private_link'), edge('q', 'b', 'a', 'private_link')],
    )
    expect(pos.size).toBe(2)
    for (const p of pos.values()) expect(Number.isFinite(p.x) && Number.isFinite(p.y)).toBe(true)
  })

  it('encodes kinds as line styles and click targets', () => {
    expect(edgeLine('chain')).toBe('solid')
    expect(edgeLine('landing')).toBe('dashed')
    expect(dashArray(edgeLine('private_link'))).toBe('2 4')
    expect(dashArray('solid')).toBeUndefined()
    expect(edgeTarget({ kind: 'chain', ref_id: 'chn_1' })).toEqual({ resource: 'forward-chains', id: 'chn_1' })
    expect(edgeTarget({ kind: 'landing', ref_id: '' })).toBeNull()
  })
})
