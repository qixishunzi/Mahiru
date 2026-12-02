// Layout and styling for the read-only global topology.
import type { ChainGraph, ChainNodeKind, Position, TopologyEdge, TopologyNode } from '@/api/types'
import { autoLayout, emptyGraph } from '@/utils/chainGraph'

/** Maps topology nodes to chain layers: entries left, external exits right. */
function layerKind(kind: string): ChainNodeKind {
  if (kind === 'chain_entry') return 'entry'
  if (kind === 'external') return 'exit'
  return 'relay'
}

/**
 * Computes positions with the same layered algorithm as the chain editor
 * (longest path layering + barycenter ordering). Edges to unknown nodes are
 * ignored.
 */
export function layoutTopology(
  nodes: TopologyNode[],
  edges: TopologyEdge[],
  gap: { x?: number; y?: number } = {},
): Map<string, Position> {
  // servers and the links between them are laid out in layers; each
  // server's nodes then hang below it as a list
  const base = nodes.filter((n) => n.kind !== 'node')
  const g: ChainGraph = emptyGraph()
  const ids = new Set(base.map((n) => n.id))
  g.nodes = base.map((n, i) => ({ id: n.id, kind: layerKind(n.kind), position: { x: 0, y: i } }))
  g.edges = edges
    .filter((e) => ids.has(e.from) && ids.has(e.to) && e.from !== e.to)
    .map((e) => ({ id: e.id, from: e.from, to: e.to }))
  const out = autoLayout(g, { gapX: gap.x ?? 320, gapY: gap.y ?? 140 })
  const pos = new Map(out.nodes.map((n) => [n.id, n.position]))

  const children = new Map<string, TopologyNode[]>()
  for (const n of nodes) {
    if (n.kind !== 'node' || !n.server_id || !pos.has(n.server_id)) continue
    children.set(n.server_id, [...(children.get(n.server_id) ?? []), n])
  }
  // re-space each column so a server's list does not run into the next card
  const columns = new Map<number, TopologyNode[]>()
  for (const n of base) {
    const x = pos.get(n.id)?.x ?? 0
    columns.set(x, [...(columns.get(x) ?? []), n])
  }
  for (const [x, col] of columns) {
    col.sort((a, b) => (pos.get(a.id)?.y ?? 0) - (pos.get(b.id)?.y ?? 0))
    let y = Math.min(...col.map((n) => pos.get(n.id)?.y ?? 0))
    for (const n of col) {
      pos.set(n.id, { x, y })
      y += n.kind === 'server' ? SERVER_H : OTHER_H
      for (const c of children.get(n.id) ?? []) {
        y += NODE_GAP
        pos.set(c.id, { x: x + NODE_INDENT, y })
        y += NODE_H
      }
      y += COLUMN_GAP
    }
  }
  return pos
}

// card sizes for the layout (TopologyNodeCard)
const SERVER_H = 118
const OTHER_H = 52
const NODE_H = 38
const NODE_GAP = 8
const NODE_INDENT = 28
const COLUMN_GAP = 48

export type EdgeLine = 'solid' | 'dashed' | 'dotted'

/** Line style encodes the link kind; colour is reserved for health. */
export function edgeLine(kind: string): EdgeLine {
  if (kind === 'landing') return 'dashed'
  if (kind === 'private_link') return 'dotted'
  return 'solid'
}

export function dashArray(line: EdgeLine): string | undefined {
  if (line === 'dashed') return '7 5'
  if (line === 'dotted') return '2 4'
  return undefined
}

/** Route for clicking an edge (chain → editor, landing → outbound, private link → link). */
export function edgeTarget(e: Pick<TopologyEdge, 'kind' | 'ref_id'>): { resource: string; id: string } | null {
  if (!e.ref_id) return null
  if (e.kind === 'chain') return { resource: 'forward-chains', id: e.ref_id }
  if (e.kind === 'landing') return { resource: 'outbounds', id: e.ref_id }
  if (e.kind === 'private_link') return { resource: 'private-links', id: e.ref_id }
  return null
}
