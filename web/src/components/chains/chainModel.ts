// Pure helpers for the chain topology editor: ChainGraph ↔ Vue Flow
// elements, palette drops, node/edge edits, issue indexing, import parsing
// and local drafts. Unit tested in __tests__/chainModel.spec.ts.

import type { Edge, Node } from '@vue-flow/core'
import type {
  ChainEdge,
  ChainEdgeStatus,
  ChainExit,
  ChainGraph,
  ChainIssue,
  ChainMember,
  ChainNode,
  ChainNodeKind,
  Position,
} from '@/api/types'
import type { ChainHopLive, ChainStatusLive } from '@/api/chains'
import { canConnect, cloneGraph, createEdge, createNode, normalizeGraph } from '@/utils/chainGraph'

export const KINDS: ChainNodeKind[] = ['entry', 'relay', 'exit']
export const EXIT_TYPES = ['node', 'inbound', 'address', 'external_node'] as const
export const ENGINES = ['userspace', 'nftables', 'nginx_stream'] as const
export const EDGE_PROTOCOLS = ['tcp', 'udp', 'both'] as const
/** internal/balancer.Strategies */
export const STRATEGIES = [
  'round_robin',
  'weighted_round_robin',
  'random',
  'weighted_random',
  'least_conn',
  'lowest_latency',
  'failover',
  'consistent_hash',
  'source_hash',
  'most_remaining_traffic',
  'most_remaining_bandwidth',
  'reset_cycle',
  'score',
] as const
export const HEALTH_KINDS = ['tcp', 'udp', 'http', 'https', 'proxy'] as const

// ---------------------------------------------------------------------------
// Vue Flow conversion
// ---------------------------------------------------------------------------

export interface ChainNodeData {
  node: ChainNode
  selected: boolean
  issues: ChainIssue[]
  live: ChainHopLive[]
  liveOn: boolean
  readonly: boolean
}

export interface ChainEdgeData {
  edge: ChainEdge
  selected: boolean
  issues: ChainIssue[]
  live: ChainEdgeStatus | null
  liveOn: boolean
}

export interface IssueIndex {
  byNode: Record<string, ChainIssue[]>
  byEdge: Record<string, ChainIssue[]>
  general: ChainIssue[]
}

export function indexIssues(issues: readonly ChainIssue[]): IssueIndex {
  const out: IssueIndex = { byNode: {}, byEdge: {}, general: [] }
  for (const i of issues) {
    if (i.edge_id) (out.byEdge[i.edge_id] ??= []).push(i)
    if (i.node_id) (out.byNode[i.node_id] ??= []).push(i)
    if (!i.edge_id && !i.node_id) out.general.push(i)
  }
  return out
}

/** Server issues first, then local ones not already reported (by code + target). */
export function mergeIssues(server: readonly ChainIssue[], local: readonly ChainIssue[]): ChainIssue[] {
  const key = (i: ChainIssue) => `${i.code}|${i.node_id ?? ''}|${i.edge_id ?? ''}`
  const seen = new Set(server.map(key))
  return [...server, ...local.filter((i) => !seen.has(key(i)))]
}

export function liveByNode(status: ChainStatusLive | null | undefined): Record<string, ChainHopLive[]> {
  const out: Record<string, ChainHopLive[]> = {}
  for (const h of status?.hops ?? []) {
    if (h.graph_node_id) (out[h.graph_node_id] ??= []).push(h)
  }
  return out
}

export function liveByEdge(status: ChainStatusLive | null | undefined): Record<string, ChainEdgeStatus> {
  const out: Record<string, ChainEdgeStatus> = {}
  for (const e of status?.edges ?? []) if (e.edge_id) out[e.edge_id] = e
  return out
}

export interface FlowOptions {
  selectedId?: string | null
  issues?: IssueIndex
  live?: ChainStatusLive | null
  liveOn?: boolean
  readonly?: boolean
}

export function toFlowNodes(graph: ChainGraph, opts: FlowOptions = {}): Node<ChainNodeData>[] {
  const live = liveByNode(opts.live)
  return graph.nodes.map((n) => ({
    id: n.id,
    type: 'chain',
    position: { x: n.position?.x ?? 0, y: n.position?.y ?? 0 },
    draggable: !opts.readonly,
    connectable: !opts.readonly,
    selectable: true,
    data: {
      node: n,
      selected: opts.selectedId === n.id,
      issues: opts.issues?.byNode[n.id] ?? [],
      live: live[n.id] ?? [],
      liveOn: !!opts.liveOn,
      readonly: !!opts.readonly,
    },
  }))
}

export function toFlowEdges(graph: ChainGraph, opts: FlowOptions = {}): Edge<ChainEdgeData>[] {
  const live = liveByEdge(opts.live)
  const ids = new Set(graph.nodes.map((n) => n.id))
  return graph.edges
    .filter((e) => ids.has(e.from) && ids.has(e.to))
    .map((e) => ({
      id: e.id,
      type: 'chain',
      source: e.from,
      target: e.to,
      selectable: true,
      data: {
        edge: e,
        selected: opts.selectedId === e.id,
        issues: opts.issues?.byEdge[e.id] ?? [],
        live: live[e.id] ?? null,
        liveOn: !!opts.liveOn,
      },
    }))
}

/** Writes canvas positions back into the graph (rounded to whole pixels). */
export function applyPositions(graph: ChainGraph, positions: Record<string, Position>): ChainGraph {
  return {
    ...graph,
    nodes: graph.nodes.map((n) => {
      const p = positions[n.id]
      return p ? { ...n, position: { x: Math.round(p.x), y: Math.round(p.y) } } : n
    }),
  }
}

// ---------------------------------------------------------------------------
// Edits
// ---------------------------------------------------------------------------

export function updateNode(graph: ChainGraph, id: string, patch: Partial<ChainNode>): ChainGraph {
  return { ...graph, nodes: graph.nodes.map((n) => (n.id === id ? { ...n, ...patch, id: n.id } : n)) }
}

export function updateEdge(graph: ChainGraph, id: string, patch: Partial<ChainEdge>): ChainGraph {
  return { ...graph, edges: graph.edges.map((e) => (e.id === id ? { ...e, ...patch, id: e.id, from: e.from, to: e.to } : e)) }
}

export function removeEdge(graph: ChainGraph, id: string): ChainGraph {
  return { ...graph, edges: graph.edges.filter((e) => e.id !== id) }
}

/**
 * Changes the kind of a layer. Entries lose incoming edges, exits lose
 * outgoing edges; exits get an exit target, other kinds a forwarding engine.
 */
export function setNodeKind(graph: ChainGraph, id: string, kind: ChainNodeKind): ChainGraph {
  const nodes = graph.nodes.map((n) => {
    if (n.id !== id || n.kind === kind) return n
    const next: ChainNode = { ...n, kind }
    if (kind === 'exit') {
      next.exit = n.exit ?? { type: 'node' }
      next.engine = undefined
    } else {
      next.exit = null
      next.engine = n.engine || 'userspace'
      next.members = n.members ?? []
    }
    return next
  })
  const edges = graph.edges.filter((e) => !((kind === 'entry' && e.to === id) || (kind === 'exit' && e.from === id)))
  return { ...graph, nodes, edges }
}

function sameMember(a: ChainMember, b: ChainMember): boolean {
  return (!!a.server_id && a.server_id === b.server_id) || (!!a.server_group_id && a.server_group_id === b.server_group_id)
}

export function hasMember(node: ChainNode, m: ChainMember): boolean {
  return (node.members ?? []).some((x) => sameMember(x, m))
}

export function addMember(graph: ChainGraph, nodeId: string, m: ChainMember): ChainGraph {
  return {
    ...graph,
    nodes: graph.nodes.map((n) =>
      n.id === nodeId && !hasMember(n, m) ? { ...n, members: [...(n.members ?? []), { weight: 1, ...m }] } : n,
    ),
  }
}

export function graphStats(graph: ChainGraph | null | undefined): { entry: number; relay: number; exit: number; edges: number } {
  const s = { entry: 0, relay: 0, exit: 0, edges: graph?.edges?.length ?? 0 }
  for (const n of graph?.nodes ?? []) if (n.kind in s) s[n.kind]++
  return s
}

// ---------------------------------------------------------------------------
// Palette drops
// ---------------------------------------------------------------------------

export const PALETTE_MIME = 'application/x-mahiru-chain'

export type PaletteItem =
  | { type: 'layer'; kind: ChainNodeKind; exit?: ChainExit['type'] }
  | { type: 'server' | 'server_group' | 'node' | 'external_node' | 'inbound'; id: string; label: string }

export function encodePaletteItem(item: PaletteItem): string {
  return JSON.stringify(item)
}

export function decodePaletteItem(raw: string | null | undefined): PaletteItem | null {
  if (!raw) return null
  try {
    const v = JSON.parse(raw) as Partial<PaletteItem> & Record<string, unknown>
    if (v.type === 'layer' && (v.kind === 'entry' || v.kind === 'relay' || v.kind === 'exit')) {
      return { type: 'layer', kind: v.kind, exit: typeof v.exit === 'string' ? v.exit : undefined }
    }
    if (
      (v.type === 'server' || v.type === 'server_group' || v.type === 'node' || v.type === 'external_node' || v.type === 'inbound') &&
      typeof v.id === 'string' &&
      v.id
    ) {
      return { type: v.type, id: v.id, label: typeof v.label === 'string' ? v.label : v.id }
    }
  } catch {
    // not ours
  }
  return null
}

export interface DropResult {
  graph: ChainGraph
  /** Node to select after the drop. */
  selectId: string | null
  /** i18n key suffix under chain.drop.* when the drop was rejected. */
  error?: 'duplicate_member' | 'members_on_exit' | 'target_on_layer'
}

/** Kind for a new layer created from a server: entry first, relays afterwards. */
export function nextLayerKind(graph: ChainGraph): ChainNodeKind {
  return graph.nodes.some((n) => n.kind === 'entry') ? 'relay' : 'entry'
}

function exitFor(item: PaletteItem): ChainExit | null {
  switch (item.type) {
    case 'node':
      return { type: 'node', node_id: item.id }
    case 'external_node':
      return { type: 'external_node', external_node_id: item.id }
    case 'inbound':
      return { type: 'inbound', inbound_id: item.id }
    case 'layer':
      return item.kind === 'exit' ? { type: item.exit ?? 'node' } : null
    default:
      return null
  }
}

function memberFor(item: PaletteItem): ChainMember | null {
  if (item.type === 'server') return { server_id: item.id, weight: 1 }
  if (item.type === 'server_group') return { server_group_id: item.id, weight: 1 }
  return null
}

/**
 * Applies a palette item dropped on the canvas (`targetId` = node under the
 * pointer, if any). Servers join layers; nodes, inbounds and external nodes
 * become exit targets; layer templates create empty layers.
 */
export function applyDrop(graph: ChainGraph, item: PaletteItem, at: Position, targetId?: string | null): DropResult {
  const target = targetId ? graph.nodes.find((n) => n.id === targetId) : undefined
  const member = memberFor(item)
  const exit = exitFor(item)
  if (target && item.type !== 'layer') {
    if (member) {
      if (target.kind === 'exit') return { graph, selectId: target.id, error: 'members_on_exit' }
      if (hasMember(target, member)) return { graph, selectId: target.id, error: 'duplicate_member' }
      return { graph: addMember(graph, target.id, member), selectId: target.id }
    }
    if (exit) {
      if (target.kind !== 'exit') return { graph, selectId: target.id, error: 'target_on_layer' }
      return { graph: updateNode(graph, target.id, { exit }), selectId: target.id }
    }
  }
  const position = { x: Math.round(at.x), y: Math.round(at.y) }
  let node: ChainNode
  if (item.type === 'layer') {
    node = createNode(graph, item.kind, { position, exit: exit ?? (item.kind === 'exit' ? { type: 'node' } : null) })
  } else if (member) {
    node = createNode(graph, nextLayerKind(graph), { position, members: [member], label: item.label })
  } else {
    node = createNode(graph, 'exit', { position, exit, label: item.label })
  }
  return { graph: { ...graph, nodes: [...graph.nodes, node] }, selectId: node.id }
}

/** Connects two layers when allowed (see utils/chainGraph canConnect). */
export function connect(graph: ChainGraph, from: string, to: string): { graph: ChainGraph; edgeId: string | null } {
  if (!canConnect(graph, from, to)) return { graph, edgeId: null }
  const edge = createEdge(graph, from, to)
  return { graph: { ...graph, edges: [...graph.edges, edge] }, edgeId: edge.id }
}

// ---------------------------------------------------------------------------
// Import / export
// ---------------------------------------------------------------------------

export type ImportError = 'json' | 'shape' | 'kind' | 'duplicate'

export function exportGraph(graph: ChainGraph): string {
  return JSON.stringify(graph, null, 2)
}

/** Parses an exported graph; accepts a bare graph or a chain object with `graph`. */
export function parseGraphJson(text: string): { graph: ChainGraph | null; error: ImportError | null; detail?: string } {
  let raw: unknown
  try {
    raw = JSON.parse(text)
  } catch (e) {
    return { graph: null, error: 'json', detail: e instanceof Error ? e.message : String(e) }
  }
  if (raw && typeof raw === 'object' && 'graph' in raw && !('nodes' in raw)) raw = (raw as { graph: unknown }).graph
  if (!raw || typeof raw !== 'object') return { graph: null, error: 'shape' }
  const g = raw as Partial<ChainGraph>
  if (!Array.isArray(g.nodes) || (g.edges !== undefined && g.edges !== null && !Array.isArray(g.edges))) {
    return { graph: null, error: 'shape' }
  }
  const seen = new Set<string>()
  for (const n of g.nodes as unknown[]) {
    if (!n || typeof n !== 'object') return { graph: null, error: 'shape' }
    const node = n as Partial<ChainNode>
    if (typeof node.id !== 'string' || !node.id) return { graph: null, error: 'shape' }
    if (node.kind !== 'entry' && node.kind !== 'relay' && node.kind !== 'exit') {
      return { graph: null, error: 'kind', detail: node.id }
    }
    if (seen.has(node.id)) return { graph: null, error: 'duplicate', detail: node.id }
    seen.add(node.id)
  }
  for (const e of (g.edges ?? []) as unknown[]) {
    if (!e || typeof e !== 'object') return { graph: null, error: 'shape' }
    const edge = e as Partial<ChainEdge>
    if (typeof edge.id !== 'string' || typeof edge.from !== 'string' || typeof edge.to !== 'string') {
      return { graph: null, error: 'shape' }
    }
  }
  const graph = normalizeGraph(g)
  graph.nodes = graph.nodes.map((n) => ({
    ...n,
    position: {
      x: Number.isFinite(Number(n.position?.x)) ? Number(n.position.x) : 0,
      y: Number.isFinite(Number(n.position?.y)) ? Number(n.position.y) : 0,
    },
  }))
  return { graph, error: null }
}

// ---------------------------------------------------------------------------
// Local drafts
// ---------------------------------------------------------------------------

export interface ChainDraft {
  /** Server version the draft was based on. */
  version: number
  graph: ChainGraph
  saved_at: string
}

export function draftKey(chainId: string): string {
  return `mahiru.chain-draft.${chainId}`
}

type StorageLike = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>

export function readDraft(storage: StorageLike | null, chainId: string): ChainDraft | null {
  if (!storage) return null
  try {
    const raw = storage.getItem(draftKey(chainId))
    if (!raw) return null
    const v = JSON.parse(raw) as Partial<ChainDraft>
    if (typeof v.version !== 'number' || typeof v.saved_at !== 'string' || !v.graph) return null
    const parsed = parseGraphJson(JSON.stringify(v.graph))
    if (!parsed.graph) return null
    return { version: v.version, graph: parsed.graph, saved_at: v.saved_at }
  } catch {
    return null
  }
}

export function writeDraft(storage: StorageLike | null, chainId: string, draft: ChainDraft): void {
  if (!storage) return
  try {
    storage.setItem(draftKey(chainId), JSON.stringify(draft))
  } catch {
    // quota exceeded or storage disabled: drafts are best effort
  }
}

export function clearDraft(storage: StorageLike | null, chainId: string): void {
  if (!storage) return
  try {
    storage.removeItem(draftKey(chainId))
  } catch {
    // ignore
  }
}

/** Stable comparison of two graphs (ignores key order produced by edits). */
export function sameGraph(a: ChainGraph | null | undefined, b: ChainGraph | null | undefined): boolean {
  if (!a || !b) return a === b
  return canonical(a) === canonical(b)
}

function sortKeys(v: unknown): unknown {
  if (Array.isArray(v)) return v.map(sortKeys)
  if (v && typeof v === 'object') {
    const out: Record<string, unknown> = {}
    for (const k of Object.keys(v as Record<string, unknown>).sort()) {
      const x = (v as Record<string, unknown>)[k]
      // Go omits nil pointers; null and absent are equivalent here
      if (x === undefined || x === null) continue
      out[k] = sortKeys(x)
    }
    return out
  }
  return v
}

export function canonical(g: ChainGraph): string {
  return JSON.stringify(sortKeys(normalizeGraph(cloneGraph(g))))
}

/** Editable chain metadata shown next to the graph. */
export interface ChainMetaForm {
  name: string
  entry_domain: string
  remark: string
}
