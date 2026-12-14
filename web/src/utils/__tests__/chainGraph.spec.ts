import { describe, expect, it } from 'vitest'
import type { ChainGraph } from '@/api/types'
import {
  History,
  addNodeToStage,
  autoLayout,
  canConnect,
  computeLayers,
  createEdge,
  createNode,
  emptyGraph,
  findCycle,
  formToGraph,
  graphToForm,
  isValidFlowConnection,
  nextId,
  normalizeGraph,
  validateGraphLocally,
} from '../chainGraph'

function sample(): ChainGraph {
  const g = emptyGraph()
  g.nodes = [
    { id: 'n1', kind: 'entry', members: [{ server_id: 'srv_a' }], position: { x: 0, y: 0 } },
    { id: 'n2', kind: 'relay', members: [{ server_id: 'srv_b' }], position: { x: 0, y: 0 } },
    { id: 'n3', kind: 'relay', members: [{ server_id: 'srv_c' }], position: { x: 0, y: 0 } },
    { id: 'n4', kind: 'exit', exit: { type: 'node', node_id: 'nod_x' }, position: { x: 0, y: 0 } },
  ]
  g.edges = [
    { id: 'e1', from: 'n1', to: 'n2' },
    { id: 'e2', from: 'n2', to: 'n4' },
    { id: 'e3', from: 'n1', to: 'n3', backup: true },
    { id: 'e4', from: 'n3', to: 'n4' },
  ]
  return g
}

describe('ids', () => {
  it('generates the next free id', () => {
    expect(nextId('n', ['n1', 'n3', 'x9'])).toBe('n4')
    expect(nextId('e', [])).toBe('e1')
  })
})

describe('layering and layout', () => {
  it('computes longest-path layers with aligned exits', () => {
    const g = sample()
    g.nodes.push({ id: 'n5', kind: 'exit', exit: { type: 'address', address: '1.1.1.1', port: 80 }, position: { x: 0, y: 0 } })
    g.edges.push({ id: 'e5', from: 'n1', to: 'n5' })
    const layers = computeLayers(g)
    expect(layers.get('n1')).toBe(0)
    expect(layers.get('n2')).toBe(1)
    expect(layers.get('n3')).toBe(1)
    expect(layers.get('n4')).toBe(2)
    expect(layers.get('n5')).toBe(2)
  })

  it('places layers left to right without overlap', () => {
    const out = autoLayout(sample(), { gapX: 100, gapY: 50 })
    const pos = Object.fromEntries(out.nodes.map((n) => [n.id, n.position]))
    expect(pos.n1!.x).toBe(0)
    expect(pos.n2!.x).toBe(100)
    expect(pos.n3!.x).toBe(100)
    expect(pos.n4!.x).toBe(200)
    expect(pos.n2!.y).not.toBe(pos.n3!.y)
    // the input graph is not mutated
    expect(sample().nodes[1]!.position).toEqual({ x: 0, y: 0 })
  })

  it('survives cycles', () => {
    const g = sample()
    g.edges.push({ id: 'e9', from: 'n4', to: 'n2' })
    expect(findCycle(g).length).toBeGreaterThan(0)
    const out = autoLayout(g)
    expect(out.nodes).toHaveLength(4)
    for (const n of out.nodes) expect(Number.isFinite(n.position.x)).toBe(true)
  })
})

describe('connect rules', () => {
  it('rejects self loops, duplicates, edges into entries, out of exits and cycles', () => {
    const g = sample()
    expect(canConnect(g, 'n2', 'n2')).toBe(false)
    expect(canConnect(g, 'n1', 'n2')).toBe(false)
    expect(canConnect(g, 'n2', 'n1')).toBe(false)
    expect(canConnect(g, 'n4', 'n2')).toBe(false)
    expect(canConnect(g, 'n2', 'n3')).toBe(true)
    g.edges.push(createEdge(g, 'n2', 'n3'))
    expect(canConnect(g, 'n3', 'n2')).toBe(false)
  })
})

describe('canvas connection validator', () => {
  it('keeps existing edges and checks only new connections', () => {
    const g = sample()
    // Vue Flow validates every edge it is given: saved edges must pass
    for (const e of g.edges) expect(isValidFlowConnection(g, { id: e.id, source: e.from, target: e.to })).toBe(true)
    // a new drag between already connected layers is still a duplicate
    expect(isValidFlowConnection(g, { source: 'n1', target: 'n2' })).toBe(false)
    // an id that does not match the endpoints is not trusted
    expect(isValidFlowConnection(g, { id: 'e1', source: 'n2', target: 'n1' })).toBe(false)
    expect(isValidFlowConnection(g, { source: 'n2', target: 'n3' })).toBe(true)
  })
})

describe('graph <-> form', () => {
  it('round-trips a graph through the form model', () => {
    const g = normalizeGraph(autoLayout(sample()))
    const form = graphToForm(g)
    expect(form.stages.map((s) => s.nodes.map((n) => n.id))).toEqual([['n1'], ['n2', 'n3'], ['n4']])
    const back = formToGraph(form)
    const sortById = <T extends { id: string }>(xs: T[]) => [...xs].sort((a, b) => a.id.localeCompare(b.id))
    expect(sortById(back.nodes)).toEqual(sortById(g.nodes))
    expect(sortById(back.edges)).toEqual(sortById(g.edges))
    expect(back.options).toEqual(g.options)
  })

  it('adds a node to a stage and links adjacent stages', () => {
    const form = graphToForm(autoLayout(sample()))
    const next = addNodeToStage(form, 1, 'relay')
    expect(next.stages[1]!.nodes).toHaveLength(3)
    const added = next.stages[1]!.nodes[2]!
    expect(added.id).toBe('n5')
    expect(next.edges.some((e) => e.from === 'n1' && e.to === 'n5')).toBe(true)
    expect(next.edges.some((e) => e.from === 'n5' && e.to === 'n4')).toBe(true)
    // original untouched
    expect(form.stages[1]!.nodes).toHaveLength(2)
  })

  it('normalises API graphs with null arrays', () => {
    const g = normalizeGraph({ nodes: null as unknown as [], edges: null as unknown as [] })
    expect(g.nodes).toEqual([])
    expect(g.edges).toEqual([])
    expect(g.options.health_check.kind).toBe('tcp')
  })
})

describe('local validation', () => {
  it('accepts a complete graph', () => {
    expect(validateGraphLocally(sample()).filter((i) => i.level === 'error')).toEqual([])
  })
  it('reports missing entry/exit, members and targets', () => {
    const g = emptyGraph()
    g.nodes.push(createNode(g, 'relay'))
    const codes = validateGraphLocally(g).map((i) => i.code)
    expect(codes).toContain('no_entry')
    expect(codes).toContain('no_exit')
    expect(codes).toContain('no_members')
  })
  it('reports cycles and unreachable exits', () => {
    const g = sample()
    g.edges = g.edges.filter((e) => e.to !== 'n4')
    const codes = validateGraphLocally(g).map((i) => i.code)
    expect(codes).toContain('entry_unreachable_exit')
    const c = sample()
    c.edges.push({ id: 'e9', from: 'n2', to: 'n3' }, { id: 'e10', from: 'n3', to: 'n2' })
    expect(validateGraphLocally(c).map((i) => i.code)).toContain('cycle')
  })
  it('reports servers missing public IP or entry address', () => {
    const g = sample()
    const servers = new Map([
      ['srv_a', { name: 'Entry-A', public_ipv4: '', public_ipv6: '', comm_address: '' }],
      ['srv_b', { name: 'Relay-B', public_ipv4: '203.0.113.10' }],
      ['srv_c', { name: 'Relay-C', public_ipv4: '203.0.113.11' }],
    ])
    const issues = validateGraphLocally(g, { servers })
    expect(issues.some((i) => i.code === 'no_address' && i.node_id === 'n1')).toBe(true)
    // Providing an entryDomain satisfies entry node n1
    const withDomain = validateGraphLocally(g, { servers, entryDomain: 'entry.example.com' })
    expect(withDomain.some((i) => i.code === 'no_address')).toBe(false)
  })
})

describe('History', () => {
  it('undoes and redoes snapshots', () => {
    const h = new History<{ v: number }>({ v: 0 })
    h.push({ v: 1 })
    h.push({ v: 2 })
    expect(h.canUndo).toBe(true)
    expect(h.undo()).toEqual({ v: 1 })
    expect(h.undo()).toEqual({ v: 0 })
    expect(h.undo()).toBeNull()
    expect(h.redo()).toEqual({ v: 1 })
    h.push({ v: 5 })
    expect(h.canRedo).toBe(false)
    expect(h.current).toEqual({ v: 5 })
  })
  it('coalesces rapid pushes with the same key and ignores no-ops', () => {
    const h = new History<{ x: number }>({ x: 0 })
    h.push({ x: 1 }, 'drag', 1000)
    h.push({ x: 2 }, 'drag', 1200)
    h.push({ x: 3 }, 'drag', 1300)
    h.push({ x: 3 }, 'other', 1400)
    expect(h.size.past).toBe(1)
    expect(h.undo()).toEqual({ x: 0 })
    h.reset({ x: 9 })
    expect(h.canUndo).toBe(false)
  })
  it('enforces the history limit', () => {
    const h = new History<number>(0, 3)
    for (let i = 1; i <= 10; i++) h.push(i)
    expect(h.size.past).toBe(3)
  })
})
