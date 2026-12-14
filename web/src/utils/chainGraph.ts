// Pure helpers for the forward-chain topology editor. The canvas (Vue Flow)
// and the classic form both edit the same `ChainGraph`; these helpers keep
// the two views consistent and are unit tested.

import type { ChainEdge, ChainGraph, ChainIssue, ChainNode, ChainNodeKind, ChainOptions } from '@/api/types'

export const LAYER_GAP_X = 300
export const NODE_GAP_Y = 150

export function defaultChainOptions(): ChainOptions {
  return {
    health_check: { enabled: true, kind: 'tcp', interval_sec: 10, timeout_ms: 3000, rise: 2, fall: 3 },
    idle_timeout_sec: 300,
    drain_sec: 300,
    proxy_protocol: 0,
    create_nodes: true,
    node_name_prefix: '',
    unified_entry: false,
  }
}

export function emptyGraph(): ChainGraph {
  return { nodes: [], edges: [], options: defaultChainOptions() }
}

/** Normalises a graph from the API (null arrays, missing options/positions). */
export function normalizeGraph(g: Partial<ChainGraph> | null | undefined): ChainGraph {
  const nodes = (g?.nodes ?? []).map((n) => ({
    ...n,
    members: n.members ?? [],
    position: n.position ?? { x: 0, y: 0 },
  }))
  const edges = (g?.edges ?? []).map((e) => ({ ...e }))
  const options = { ...defaultChainOptions(), ...(g?.options ?? {}) }
  options.health_check = { ...defaultChainOptions().health_check, ...(g?.options?.health_check ?? {}) }
  return { nodes, edges, options }
}

export function cloneGraph(g: ChainGraph): ChainGraph {
  return JSON.parse(JSON.stringify(g)) as ChainGraph
}

/** Next free id with the given prefix: n1, n2, … */
export function nextId(prefix: string, existing: Iterable<string>): string {
  let max = 0
  const re = new RegExp(`^${prefix}(\\d+)$`)
  for (const id of existing) {
    const m = re.exec(id)
    if (m) max = Math.max(max, Number(m[1]))
  }
  return `${prefix}${max + 1}`
}

export function createNode(graph: ChainGraph, kind: ChainNodeKind, partial: Partial<ChainNode> = {}): ChainNode {
  const id = nextId('n', graph.nodes.map((n) => n.id))
  const node: ChainNode = {
    id,
    kind,
    label: '',
    members: [],
    listen_port: 0,
    engine: kind === 'exit' ? undefined : 'userspace',
    exit: kind === 'exit' ? { type: 'node' } : null,
    position: { x: 0, y: 0 },
    ...partial,
  }
  return node
}

export function createEdge(graph: ChainGraph, from: string, to: string, partial: Partial<ChainEdge> = {}): ChainEdge {
  return {
    id: nextId('e', graph.edges.map((e) => e.id)),
    from,
    to,
    protocol: 'tcp',
    strategy: 'round_robin',
    backup: false,
    ...partial,
  }
}

/** Whether a new edge from → to is structurally acceptable. */
export function canConnect(graph: ChainGraph, from: string, to: string): boolean {
  if (from === to) return false
  const a = graph.nodes.find((n) => n.id === from)
  const b = graph.nodes.find((n) => n.id === to)
  if (!a || !b) return false
  if (a.kind === 'exit' || b.kind === 'entry') return false
  if (graph.edges.some((e) => e.from === from && e.to === to)) return false
  // reject edges that would close a cycle
  return !reaches(graph, to, from)
}

/**
 * Validator for Vue Flow's `is-valid-connection`. Vue Flow calls it for the
 * connection the user is dragging and also for every edge handed to it
 * through `:edges`; an edge that already belongs to the graph must pass, or
 * the canvas silently drops it. Only new connections go through
 * {@link canConnect}.
 */
export function isValidFlowConnection(graph: ChainGraph, c: { id?: string; source: string; target: string }): boolean {
  if (c.id && graph.edges.some((e) => e.id === c.id && e.from === c.source && e.to === c.target)) return true
  return canConnect(graph, c.source, c.target)
}

function adjacency(graph: ChainGraph): Map<string, string[]> {
  const adj = new Map<string, string[]>()
  for (const n of graph.nodes) adj.set(n.id, [])
  for (const e of graph.edges) {
    if (adj.has(e.from) && adj.has(e.to)) adj.get(e.from)!.push(e.to)
  }
  return adj
}

/** True when `to` is reachable from `from`. */
export function reaches(graph: ChainGraph, from: string, to: string): boolean {
  const adj = adjacency(graph)
  const seen = new Set<string>()
  const stack = [from]
  while (stack.length) {
    const cur = stack.pop()!
    if (cur === to) return true
    if (seen.has(cur)) continue
    seen.add(cur)
    for (const nx of adj.get(cur) ?? []) stack.push(nx)
  }
  return false
}

/** Returns the ids of nodes on a cycle (empty when acyclic). Three-colour DFS. */
export function findCycle(graph: ChainGraph): string[] {
  const adj = adjacency(graph)
  const color = new Map<string, 0 | 1 | 2>()
  const parent = new Map<string, string>()
  for (const n of graph.nodes) color.set(n.id, 0)
  for (const start of graph.nodes.map((n) => n.id)) {
    if (color.get(start) !== 0) continue
    const stack: [string, number][] = [[start, 0]]
    color.set(start, 1)
    while (stack.length) {
      const top = stack[stack.length - 1]!
      const [node, idx] = top
      const next = adj.get(node) ?? []
      if (idx < next.length) {
        top[1]++
        const nx = next[idx]!
        const c = color.get(nx)
        if (c === 0) {
          color.set(nx, 1)
          parent.set(nx, node)
          stack.push([nx, 0])
        } else if (c === 1) {
          const cycle = [nx]
          let cur = node
          while (cur !== nx && cur !== undefined) {
            cycle.push(cur)
            cur = parent.get(cur)!
          }
          return cycle.reverse()
        }
      } else {
        color.set(node, 2)
        stack.pop()
      }
    }
  }
  return []
}

/**
 * Longest-path layering. Nodes without incoming edges start at layer 0
 * (entries are always layer 0). With `alignExits`, exit nodes are moved to
 * the last layer so paths of different lengths end in one column. Nodes on
 * cycles are placed after their deepest resolved predecessor.
 */
export function computeLayers(graph: ChainGraph, alignExits = true): Map<string, number> {
  const ids = graph.nodes.map((n) => n.id)
  const incoming = new Map<string, string[]>()
  const outgoing = new Map<string, string[]>()
  for (const id of ids) {
    incoming.set(id, [])
    outgoing.set(id, [])
  }
  for (const e of graph.edges) {
    if (!incoming.has(e.to) || !outgoing.has(e.from)) continue
    incoming.get(e.to)!.push(e.from)
    outgoing.get(e.from)!.push(e.to)
  }
  const layer = new Map<string, number>()
  const indeg = new Map<string, number>()
  for (const id of ids) indeg.set(id, incoming.get(id)!.length)
  const queue: string[] = []
  for (const n of graph.nodes) {
    if (indeg.get(n.id) === 0 || n.kind === 'entry') {
      layer.set(n.id, 0)
      if (indeg.get(n.id) === 0) queue.push(n.id)
    }
  }
  const processed = new Set<string>()
  while (queue.length) {
    const cur = queue.shift()!
    if (processed.has(cur)) continue
    processed.add(cur)
    for (const nx of outgoing.get(cur) ?? []) {
      layer.set(nx, Math.max(layer.get(nx) ?? 0, (layer.get(cur) ?? 0) + 1))
      indeg.set(nx, (indeg.get(nx) ?? 1) - 1)
      if (indeg.get(nx) === 0) queue.push(nx)
    }
  }
  // Unprocessed nodes are on (or behind) a cycle.
  let guard = ids.length + 1
  while (processed.size < ids.length && guard-- > 0) {
    for (const id of ids) {
      if (processed.has(id)) continue
      const preds = incoming.get(id)!.filter((p) => processed.has(p))
      const base = preds.length ? Math.max(...preds.map((p) => layer.get(p) ?? 0)) + 1 : (layer.get(id) ?? 0)
      layer.set(id, base)
      processed.add(id)
      break
    }
  }
  for (const n of graph.nodes) {
    if (n.kind === 'entry') layer.set(n.id, 0)
  }
  if (alignExits && graph.nodes.length) {
    const maxNonExit = Math.max(0, ...graph.nodes.filter((n) => n.kind !== 'exit').map((n) => layer.get(n.id) ?? 0))
    const maxAll = Math.max(0, ...[...layer.values()])
    const target = Math.max(maxAll, graph.nodes.some((n) => n.kind !== 'exit') ? maxNonExit + 1 : 0)
    for (const n of graph.nodes) {
      if (n.kind === 'exit') layer.set(n.id, target)
    }
  }
  return layer
}

/**
 * Auto layout: left-to-right layers, barycenter ordering inside each layer.
 * Returns a new graph; the input is not modified.
 */
export function autoLayout(graph: ChainGraph, opts: { gapX?: number; gapY?: number } = {}): ChainGraph {
  const gapX = opts.gapX ?? LAYER_GAP_X
  const gapY = opts.gapY ?? NODE_GAP_Y
  const out = cloneGraph(graph)
  const layer = computeLayers(out)
  const maxLayer = Math.max(0, ...[...layer.values()])
  const columns: string[][] = Array.from({ length: maxLayer + 1 }, () => [])
  // initial order: stable by kind then by previous y then id
  const sorted = [...out.nodes].sort((a, b) => a.position.y - b.position.y || a.id.localeCompare(b.id))
  for (const n of sorted) columns[layer.get(n.id) ?? 0]!.push(n.id)

  const preds = new Map<string, string[]>()
  const succs = new Map<string, string[]>()
  for (const n of out.nodes) {
    preds.set(n.id, [])
    succs.set(n.id, [])
  }
  for (const e of out.edges) {
    preds.get(e.to)?.push(e.from)
    succs.get(e.from)?.push(e.to)
  }
  const indexOf = () => {
    const m = new Map<string, number>()
    columns.forEach((col) => col.forEach((id, i) => m.set(id, i)))
    return m
  }
  const bary = (ids: string[], pos: Map<string, number>, fallback: number) => {
    const vals = ids.map((x) => pos.get(x)).filter((v): v is number => v !== undefined)
    return vals.length ? vals.reduce((a, b) => a + b, 0) / vals.length : fallback
  }
  for (let sweep = 0; sweep < 4; sweep++) {
    const down = sweep % 2 === 0
    const order = down ? columns.map((_, i) => i).slice(1) : columns.map((_, i) => i).reverse().slice(1)
    for (const li of order) {
      const pos = indexOf()
      const col = columns[li]!
      const keyed = col.map((id, i) => ({
        id,
        k: bary(down ? preds.get(id)! : succs.get(id)!, pos, i),
        i,
      }))
      keyed.sort((a, b) => a.k - b.k || a.i - b.i)
      columns[li] = keyed.map((x) => x.id)
    }
  }
  const tallest = Math.max(1, ...columns.map((c) => c.length))
  const byId = new Map(out.nodes.map((n) => [n.id, n]))
  columns.forEach((col, li) => {
    const offset = ((tallest - col.length) * gapY) / 2
    col.forEach((id, i) => {
      const n = byId.get(id)!
      n.position = { x: li * gapX, y: offset + i * gapY }
    })
  })
  return out
}

// ---------------------------------------------------------------------------
// Graph ↔ form conversion
// ---------------------------------------------------------------------------

/** Form view of a chain: nodes grouped into ordered stages (columns). */
export interface ChainFormStage {
  index: number
  nodes: ChainNode[]
}

export interface ChainFormModel {
  stages: ChainFormStage[]
  edges: ChainEdge[]
  options: ChainOptions
}

export function graphToForm(graph: ChainGraph): ChainFormModel {
  const g = normalizeGraph(graph)
  const layer = computeLayers(g)
  const maxLayer = g.nodes.length ? Math.max(...[...layer.values()]) : -1
  const stages: ChainFormStage[] = []
  for (let i = 0; i <= maxLayer; i++) {
    const nodes = g.nodes
      .filter((n) => (layer.get(n.id) ?? 0) === i)
      .sort((a, b) => a.position.y - b.position.y || a.id.localeCompare(b.id))
    if (nodes.length) stages.push({ index: stages.length, nodes })
  }
  return { stages, edges: g.edges, options: g.options }
}

/**
 * Builds a graph from the form model. Existing positions are kept; nodes
 * without a position (0,0 and more than one node) get an automatic layout.
 */
export function formToGraph(form: ChainFormModel): ChainGraph {
  const nodes = form.stages.flatMap((s) => s.nodes.map((n) => ({ ...n, position: { ...n.position } })))
  const ids = new Set(nodes.map((n) => n.id))
  const edges = form.edges.filter((e) => ids.has(e.from) && ids.has(e.to)).map((e) => ({ ...e }))
  const graph: ChainGraph = { nodes, edges, options: { ...form.options } }
  const unplaced = nodes.filter((n) => n.position.x === 0 && n.position.y === 0)
  return unplaced.length > 1 ? autoLayout(graph) : graph
}

/** Adds a node to a stage and links it with every node of the adjacent stages. */
export function addNodeToStage(form: ChainFormModel, stageIndex: number, kind: ChainNodeKind): ChainFormModel {
  const graph = formToGraph({ ...form, stages: form.stages })
  const node = createNode(graph, kind)
  const stages = form.stages.map((s) => ({ ...s, nodes: [...s.nodes] }))
  while (stages.length <= stageIndex) stages.push({ index: stages.length, nodes: [] })
  stages[stageIndex]!.nodes.push(node)
  const edges = [...form.edges]
  const tmp: ChainGraph = { nodes: stages.flatMap((s) => s.nodes), edges, options: form.options }
  const prev = stageIndex > 0 ? stages[stageIndex - 1]!.nodes : []
  const next = stages[stageIndex + 1]?.nodes ?? []
  for (const p of prev) {
    if (canConnect(tmp, p.id, node.id)) edges.push(createEdge(tmp, p.id, node.id))
  }
  for (const n of next) {
    if (canConnect(tmp, node.id, n.id)) edges.push(createEdge(tmp, node.id, n.id))
  }
  return { stages: stages.map((s, i) => ({ ...s, index: i })), edges, options: form.options }
}

export function removeNode(graph: ChainGraph, id: string): ChainGraph {
  return {
    ...graph,
    nodes: graph.nodes.filter((n) => n.id !== id),
    edges: graph.edges.filter((e) => e.from !== id && e.to !== id),
  }
}

// ---------------------------------------------------------------------------
// Local validation (instant feedback; the backend `validate` is authoritative)
// ---------------------------------------------------------------------------

export interface LocalValidateServerInfo {
  name?: string
  public_ipv4?: string
  public_ipv6?: string
  comm_address?: string
}

export interface LocalValidateOptions {
  servers?: ReadonlyMap<string, LocalValidateServerInfo>
  entryDomain?: string
}

export function validateGraphLocally(graph: ChainGraph, opts?: LocalValidateOptions): ChainIssue[] {
  const issues: ChainIssue[] = []
  const ids = new Set<string>()
  for (const n of graph.nodes) {
    if (ids.has(n.id)) issues.push({ level: 'error', code: 'duplicate_node_id', message: n.id, node_id: n.id })
    ids.add(n.id)
  }
  const eids = new Set<string>()
  for (const e of graph.edges) {
    if (eids.has(e.id)) issues.push({ level: 'error', code: 'duplicate_edge_id', message: e.id, edge_id: e.id })
    eids.add(e.id)
    if (!ids.has(e.from) || !ids.has(e.to)) {
      issues.push({ level: 'error', code: 'dangling_edge', message: `${e.from} → ${e.to}`, edge_id: e.id })
    }
  }
  const entries = graph.nodes.filter((n) => n.kind === 'entry')
  const exits = graph.nodes.filter((n) => n.kind === 'exit')
  if (!entries.length) issues.push({ level: 'error', code: 'no_entry', message: '' })
  if (!exits.length) issues.push({ level: 'error', code: 'no_exit', message: '' })
  for (const n of graph.nodes) {
    if (n.kind !== 'exit' && !(n.members && n.members.length)) {
      issues.push({ level: 'error', code: 'no_members', message: n.label || n.id, node_id: n.id })
    } else if (n.kind !== 'exit' && opts?.servers?.size) {
      for (const m of n.members ?? []) {
        if (m.server_group_id || !m.server_id) continue
        if (m.address?.trim()) continue
        if (n.kind === 'entry' && opts.entryDomain?.trim()) continue
        const srv = opts.servers.get(m.server_id)
        if (srv && !srv.comm_address?.trim() && !srv.public_ipv4?.trim() && !srv.public_ipv6?.trim()) {
          issues.push({ level: 'error', code: 'no_address', message: srv.name || m.server_id, node_id: n.id })
        }
      }
    }
    if (n.kind === 'exit') {
      const x = n.exit
      const ok =
        !!x &&
        ((x.type === 'node' && !!x.node_id) ||
          (x.type === 'inbound' && !!x.inbound_id) ||
          (x.type === 'address' && !!x.address && !!x.port) ||
          (x.type === 'external_node' && !!x.external_node_id))
      if (!ok) issues.push({ level: 'error', code: 'exit_target_missing', message: n.label || n.id, node_id: n.id })
    }
  }
  for (const e of graph.edges) {
    const from = graph.nodes.find((n) => n.id === e.from)
    const to = graph.nodes.find((n) => n.id === e.to)
    if (from?.kind === 'exit') issues.push({ level: 'error', code: 'exit_has_outgoing', message: e.id, edge_id: e.id })
    if (to?.kind === 'entry') issues.push({ level: 'error', code: 'entry_has_incoming', message: e.id, edge_id: e.id })
  }
  const cycle = findCycle(graph)
  if (cycle.length) {
    issues.push({ level: 'error', code: 'cycle', message: cycle.join(' → '), node_id: cycle[0] })
  }
  if (!cycle.length) {
    for (const en of entries) {
      if (!exits.some((x) => reaches(graph, en.id, x.id))) {
        issues.push({ level: 'error', code: 'entry_unreachable_exit', message: en.label || en.id, node_id: en.id })
      }
    }
    for (const n of graph.nodes) {
      if (n.kind === 'entry') continue
      if (!entries.some((en) => reaches(graph, en.id, n.id))) {
        issues.push({ level: 'warning', code: 'unreachable_node', message: n.label || n.id, node_id: n.id })
      }
    }
  }
  return issues
}

// ---------------------------------------------------------------------------
// Undo / redo
// ---------------------------------------------------------------------------

/**
 * Snapshot based undo/redo history. Consecutive pushes sharing a `coalesce`
 * key within `windowMs` replace the last entry (e.g. dragging a node).
 */
export class History<T> {
  private past: T[] = []
  private future: T[] = []
  private present: T
  private lastKey: string | null = null
  private lastAt = 0

  constructor(
    initial: T,
    private readonly limit = 100,
    private readonly clone: (v: T) => T = (v) => JSON.parse(JSON.stringify(v)) as T,
  ) {
    this.present = this.clone(initial)
  }

  get current(): T {
    return this.clone(this.present)
  }

  get canUndo(): boolean {
    return this.past.length > 0
  }

  get canRedo(): boolean {
    return this.future.length > 0
  }

  get size(): { past: number; future: number } {
    return { past: this.past.length, future: this.future.length }
  }

  push(next: T, coalesce?: string, now: number = Date.now(), windowMs = 800): void {
    const snapshot = this.clone(next)
    if (JSON.stringify(snapshot) === JSON.stringify(this.present)) return
    const merge = coalesce !== undefined && coalesce === this.lastKey && now - this.lastAt <= windowMs
    if (!merge) {
      this.past.push(this.present)
      if (this.past.length > this.limit) this.past.shift()
    }
    this.present = snapshot
    this.future = []
    this.lastKey = coalesce ?? null
    this.lastAt = now
  }

  undo(): T | null {
    const prev = this.past.pop()
    if (prev === undefined) return null
    this.future.push(this.present)
    this.present = prev
    this.lastKey = null
    return this.clone(prev)
  }

  redo(): T | null {
    const next = this.future.pop()
    if (next === undefined) return null
    this.past.push(this.present)
    this.present = next
    this.lastKey = null
    return this.clone(next)
  }

  reset(value: T): void {
    this.past = []
    this.future = []
    this.present = this.clone(value)
    this.lastKey = null
  }
}
