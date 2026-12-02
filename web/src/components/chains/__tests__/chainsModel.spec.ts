import { describe, expect, it } from 'vitest'
import type { ChainGraph, ChainIssue } from '@/api/types'
import { emptyGraph } from '@/utils/chainGraph'
import {
  addMember,
  applyDrop,
  applyPositions,
  canonical,
  clearDraft,
  connect,
  decodePaletteItem,
  encodePaletteItem,
  exportGraph,
  graphStats,
  indexIssues,
  liveByEdge,
  liveByNode,
  mergeIssues,
  nextLayerKind,
  parseGraphJson,
  readDraft,
  removeEdge,
  sameGraph,
  setNodeKind,
  toFlowEdges,
  toFlowNodes,
  updateEdge,
  updateNode,
  writeDraft,
} from '../chainModel'

function sample(): ChainGraph {
  const g = emptyGraph()
  g.nodes = [
    { id: 'n1', kind: 'entry', members: [{ server_id: 'srv_a', weight: 1 }], position: { x: 0, y: 0 } },
    { id: 'n2', kind: 'relay', members: [{ server_id: 'srv_b', weight: 1 }], position: { x: 300, y: 0 } },
    { id: 'n3', kind: 'exit', exit: { type: 'node', node_id: 'nod_x' }, position: { x: 600, y: 0 } },
  ]
  g.edges = [
    { id: 'e1', from: 'n1', to: 'n2', protocol: 'tcp' },
    { id: 'e2', from: 'n2', to: 'n3', protocol: 'tcp' },
  ]
  return g
}

class MemoryStorage {
  private m = new Map<string, string>()
  getItem(k: string) {
    return this.m.has(k) ? this.m.get(k)! : null
  }
  setItem(k: string, v: string) {
    this.m.set(k, v)
  }
  removeItem(k: string) {
    this.m.delete(k)
  }
}

describe('vue flow conversion', () => {
  it('maps nodes with selection, issues and live hops', () => {
    const issues: ChainIssue[] = [{ level: 'error', code: 'empty_layer', message: 'x', node_id: 'n2' }]
    const nodes = toFlowNodes(sample(), {
      selectedId: 'n2',
      issues: indexIssues(issues),
      live: { status: 'active', hops: [{ graph_node_id: 'n2', server_id: 'srv_b', cpu: 12 }] },
      liveOn: true,
    })
    expect(nodes.map((n) => n.id)).toEqual(['n1', 'n2', 'n3'])
    const n2 = nodes[1]!
    expect(n2.type).toBe('chain')
    expect(n2.position).toEqual({ x: 300, y: 0 })
    expect(n2.data?.selected).toBe(true)
    expect(n2.data?.issues).toHaveLength(1)
    expect(n2.data?.live[0]?.cpu).toBe(12)
    expect(nodes[0]!.data?.selected).toBe(false)
    expect(nodes[0]!.draggable).toBe(true)
    expect(toFlowNodes(sample(), { readonly: true })[0]!.draggable).toBe(false)
  })

  it('maps edges to source/target and drops dangling edges', () => {
    const g = sample()
    g.edges.push({ id: 'e9', from: 'n1', to: 'missing' })
    const edges = toFlowEdges(g, {
      selectedId: 'e1',
      live: { status: 'active', edges: [{ edge_id: 'e2', active: true, latency_ms: 31, loss_pct: 0, availability: 1 }] },
    })
    expect(edges.map((e) => [e.id, e.source, e.target])).toEqual([
      ['e1', 'n1', 'n2'],
      ['e2', 'n2', 'n3'],
    ])
    expect(edges[0]!.data?.selected).toBe(true)
    expect(edges[1]!.data?.live?.latency_ms).toBe(31)
  })

  it('writes rounded positions back', () => {
    const g = applyPositions(sample(), { n2: { x: 10.4, y: 20.6 } })
    expect(g.nodes[1]!.position).toEqual({ x: 10, y: 21 })
    expect(g.nodes[0]!.position).toEqual({ x: 0, y: 0 })
  })
})

describe('issues and live status', () => {
  it('indexes issues by node, edge and general', () => {
    const idx = indexIssues([
      { level: 'error', code: 'a', message: '', node_id: 'n1' },
      { level: 'warning', code: 'b', message: '', edge_id: 'e1' },
      { level: 'error', code: 'no_exit', message: '' },
    ])
    expect(idx.byNode.n1).toHaveLength(1)
    expect(idx.byEdge.e1).toHaveLength(1)
    expect(idx.general).toHaveLength(1)
  })
  it('merges server and local issues without duplicates', () => {
    const server: ChainIssue[] = [{ level: 'error', code: 'no_exit', message: 'server' }]
    const local: ChainIssue[] = [
      { level: 'error', code: 'no_exit', message: 'local' },
      { level: 'error', code: 'no_members', message: '', node_id: 'n2' },
    ]
    const merged = mergeIssues(server, local)
    expect(merged.map((i) => i.message)).toEqual(['server', ''])
  })
  it('groups live hops by graph node', () => {
    const s = { status: 'active', hops: [
      { graph_node_id: 'n1', server_id: 'a' },
      { graph_node_id: 'n1', server_id: 'b' },
      { graph_node_id: '', server_id: 'c' },
    ] }
    expect(liveByNode(s).n1).toHaveLength(2)
    expect(Object.keys(liveByNode(s))).toEqual(['n1'])
    expect(liveByEdge(null)).toEqual({})
  })
})

describe('edits', () => {
  it('updates nodes and edges without touching identity', () => {
    let g = updateNode(sample(), 'n2', { label: 'HK relay', id: 'hacked' })
    expect(g.nodes[1]!.label).toBe('HK relay')
    expect(g.nodes[1]!.id).toBe('n2')
    g = updateEdge(g, 'e1', { strategy: 'failover', from: 'n3' })
    expect(g.edges[0]!.strategy).toBe('failover')
    expect(g.edges[0]!.from).toBe('n1')
    g = removeEdge(g, 'e1')
    expect(g.edges.map((e) => e.id)).toEqual(['e2'])
  })

  it('changing kind drops edges that become invalid', () => {
    const toEntry = setNodeKind(sample(), 'n2', 'entry')
    expect(toEntry.edges.map((e) => e.id)).toEqual(['e2'])
    const toExit = setNodeKind(sample(), 'n2', 'exit')
    expect(toExit.edges.map((e) => e.id)).toEqual(['e1'])
    expect(toExit.nodes[1]!.exit).toEqual({ type: 'node' })
    const back = setNodeKind(toExit, 'n2', 'relay')
    expect(back.nodes[1]!.exit).toBeNull()
    expect(back.nodes[1]!.engine).toBe('userspace')
  })

  it('adds members once', () => {
    let g = addMember(sample(), 'n2', { server_id: 'srv_c' })
    g = addMember(g, 'n2', { server_id: 'srv_c' })
    g = addMember(g, 'n2', { server_group_id: 'sgr_1' })
    expect(g.nodes[1]!.members).toEqual([
      { server_id: 'srv_b', weight: 1 },
      { weight: 1, server_id: 'srv_c' },
      { weight: 1, server_group_id: 'sgr_1' },
    ])
  })

  it('connects only valid pairs', () => {
    const g = sample()
    expect(connect(g, 'n3', 'n1').edgeId).toBeNull()
    const r = connect(g, 'n1', 'n3')
    expect(r.edgeId).toBe('e3')
    expect(r.graph.edges).toHaveLength(3)
  })

  it('counts layers', () => {
    expect(graphStats(sample())).toEqual({ entry: 1, relay: 1, exit: 1, edges: 2 })
    expect(graphStats(null)).toEqual({ entry: 0, relay: 0, exit: 0, edges: 0 })
  })
})

describe('palette drops', () => {
  it('round-trips palette items', () => {
    const item = { type: 'server' as const, id: 'srv_x', label: 'Tokyo' }
    expect(decodePaletteItem(encodePaletteItem(item))).toEqual(item)
    expect(decodePaletteItem('{"type":"layer","kind":"exit","exit":"address"}')).toEqual({ type: 'layer', kind: 'exit', exit: 'address' })
    expect(decodePaletteItem('nonsense')).toBeNull()
    expect(decodePaletteItem('{"type":"server"}')).toBeNull()
  })

  it('creates an entry first, then relays, from servers', () => {
    const g0 = emptyGraph()
    expect(nextLayerKind(g0)).toBe('entry')
    const r1 = applyDrop(g0, { type: 'server', id: 'srv_a', label: 'A' }, { x: 10.2, y: 20 })
    expect(r1.graph.nodes[0]).toMatchObject({ id: 'n1', kind: 'entry', members: [{ server_id: 'srv_a', weight: 1 }], position: { x: 10, y: 20 } })
    expect(r1.selectId).toBe('n1')
    const r2 = applyDrop(r1.graph, { type: 'server_group', id: 'sgr_1', label: 'G' }, { x: 300, y: 0 })
    expect(r2.graph.nodes[1]).toMatchObject({ kind: 'relay', members: [{ server_group_id: 'sgr_1', weight: 1 }] })
  })

  it('adds servers to the layer under the pointer and rejects invalid targets', () => {
    const ok = applyDrop(sample(), { type: 'server', id: 'srv_z', label: 'Z' }, { x: 0, y: 0 }, 'n2')
    expect(ok.error).toBeUndefined()
    expect(ok.graph.nodes[1]!.members).toHaveLength(2)
    expect(applyDrop(sample(), { type: 'server', id: 'srv_b', label: 'B' }, { x: 0, y: 0 }, 'n2').error).toBe('duplicate_member')
    expect(applyDrop(sample(), { type: 'server', id: 'srv_z', label: 'Z' }, { x: 0, y: 0 }, 'n3').error).toBe('members_on_exit')
    expect(applyDrop(sample(), { type: 'node', id: 'nod_y', label: 'Y' }, { x: 0, y: 0 }, 'n1').error).toBe('target_on_layer')
  })

  it('turns nodes into exit targets', () => {
    const onExit = applyDrop(sample(), { type: 'external_node', id: 'exn_1', label: 'E' }, { x: 0, y: 0 }, 'n3')
    expect(onExit.graph.nodes[2]!.exit).toEqual({ type: 'external_node', external_node_id: 'exn_1' })
    const fresh = applyDrop(sample(), { type: 'node', id: 'nod_y', label: 'Y' }, { x: 5, y: 5 })
    expect(fresh.graph.nodes[3]).toMatchObject({ kind: 'exit', exit: { type: 'node', node_id: 'nod_y' }, label: 'Y' })
    const layer = applyDrop(sample(), { type: 'layer', kind: 'exit', exit: 'address' }, { x: 0, y: 0 }, 'n1')
    expect(layer.graph.nodes[3]).toMatchObject({ kind: 'exit', exit: { type: 'address' } })
  })
})

describe('import / export', () => {
  it('round-trips through JSON', () => {
    const text = exportGraph(sample())
    const r = parseGraphJson(text)
    expect(r.error).toBeNull()
    expect(sameGraph(r.graph, sample())).toBe(true)
  })
  it('accepts a wrapped chain object and fills defaults', () => {
    const r = parseGraphJson(JSON.stringify({ name: 'x', graph: { nodes: [{ id: 'a', kind: 'entry' }] } }))
    expect(r.error).toBeNull()
    expect(r.graph!.edges).toEqual([])
    expect(r.graph!.nodes[0]!.position).toEqual({ x: 0, y: 0 })
    expect(r.graph!.options.health_check).toBeDefined()
  })
  it('reports errors', () => {
    expect(parseGraphJson('{').error).toBe('json')
    expect(parseGraphJson('[]').error).toBe('shape')
    expect(parseGraphJson('{"nodes":[{"id":"a","kind":"hub"}]}').error).toBe('kind')
    expect(parseGraphJson('{"nodes":[{"id":"a","kind":"entry"},{"id":"a","kind":"exit"}]}').error).toBe('duplicate')
    expect(parseGraphJson('{"nodes":[],"edges":[{"id":"e1"}]}').error).toBe('shape')
  })
})

describe('drafts and comparison', () => {
  it('stores, reads and clears drafts', () => {
    const s = new MemoryStorage()
    expect(readDraft(s, 'chn_1')).toBeNull()
    writeDraft(s, 'chn_1', { version: 3, graph: sample(), saved_at: '2026-11-30T00:00:00Z' })
    const d = readDraft(s, 'chn_1')
    expect(d?.version).toBe(3)
    expect(sameGraph(d!.graph, sample())).toBe(true)
    clearDraft(s, 'chn_1')
    expect(readDraft(s, 'chn_1')).toBeNull()
    s.setItem('mahiru.chain-draft.chn_2', '{"version":"x"}')
    expect(readDraft(s, 'chn_2')).toBeNull()
    expect(readDraft(null, 'chn_1')).toBeNull()
  })
  it('compares graphs independent of key order', () => {
    const a = sample()
    const b = JSON.parse(JSON.stringify(sample())) as ChainGraph
    b.nodes[0] = { position: { y: 0, x: 0 }, members: [{ weight: 1, server_id: 'srv_a' }], kind: 'entry', id: 'n1' }
    expect(sameGraph(a, b)).toBe(true)
    expect(canonical(a)).toBe(canonical(b))
    b.edges[0]!.protocol = 'udp'
    expect(sameGraph(a, b)).toBe(false)
  })
  it('treats null and absent fields as equal (Go omitempty)', () => {
    const a = sample()
    const b = sample()
    b.nodes[1] = { ...b.nodes[1]!, exit: null }
    expect(sameGraph(a, b)).toBe(true)
  })
})
