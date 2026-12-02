import { adminApi } from './index'
import { resourceApi } from './resources'
import type {
  ChainEdgeStatus,
  ChainGraph,
  ChainHopStatus,
  ChainValidation,
  Deployment,
  ForwardChain,
  ForwardTarget,
  ResourceVersion,
} from './types'

// Forward-chain endpoints (docs/API.md "转发与拓扑").

/**
 * One deployed forward rule of a chain as reported by
 * GET /forward-chains/{id}/status. Beyond the API.md fields the backend also
 * returns the server name/status and the server's latest CPU / memory
 * sample, which the canvas shows as live load.
 */
export interface ChainHopLive extends Partial<ChainHopStatus> {
  graph_node_id: string
  server_id: string
  server_name?: string
  server_status?: string
  cpu?: number | null
  mem_used?: number | null
  mem_total?: number | null
  targets?: unknown
}

export interface ChainStatusLive {
  status: string
  version?: number
  deployed_version?: number
  deployment?: Deployment | null
  hops?: ChainHopLive[] | null
  edges?: ChainEdgeStatus[] | null
}

/** Compiled rule of GET /forward-chains/{id}/preview (backend topology.RulePlan). */
export interface ChainRulePlan {
  server_id: string
  graph_node_id: string
  edge_key: string
  name: string
  protocol: string
  listen_port: number
  targets: ForwardTarget[]
  strategy: string
  engine: string
  entry: boolean
}

export interface ChainCreateInput {
  name: string
  mode: 'port_forward'
  entry_domain?: string
  remark?: string
}

const base = (id: string) => `/forward-chains/${encodeURIComponent(id)}`

export const chainApi = {
  get(id: string, signal?: AbortSignal): Promise<ForwardChain> {
    return resourceApi.get<ForwardChain>('forward-chains', id, signal)
  },
  create(body: ChainCreateInput): Promise<ForwardChain> {
    return resourceApi.create<ForwardChain>('forward-chains', { ...body })
  },
  update(id: string, patch: Partial<Pick<ForwardChain, 'name' | 'entry_domain' | 'remark'>> & { graph?: ChainGraph }): Promise<ForwardChain> {
    return resourceApi.update<ForwardChain>('forward-chains', id, patch)
  },
  validate(id: string): Promise<ChainValidation> {
    return adminApi.post<ChainValidation>(`${base(id)}/validate`, {})
  },
  deploy(id: string): Promise<Deployment> {
    return adminApi.post<Deployment>(`${base(id)}/deploy`, {})
  },
  status(id: string, signal?: AbortSignal): Promise<ChainStatusLive> {
    return adminApi.get<ChainStatusLive>(`${base(id)}/status`, undefined, { signal })
  },
  async versions(id: string, signal?: AbortSignal): Promise<ResourceVersion[]> {
    return (await adminApi.get<ResourceVersion[] | null>(`${base(id)}/versions`, undefined, { signal })) ?? []
  },
  restore(id: string, version: number): Promise<ForwardChain> {
    return adminApi.post<ForwardChain>(`${base(id)}/versions/${version}/restore`, {})
  },
  preview(id: string, signal?: AbortSignal): Promise<unknown> {
    return adminApi.get<unknown>(`${base(id)}/preview`, undefined, { signal })
  },
}

function pick(o: Record<string, unknown>, ...keys: string[]): unknown {
  for (const k of keys) if (k in o) return o[k]
  return undefined
}

/**
 * Normalises the compiled preview (`{rules, entries, exit}` in snake_case).
 * The Go-cased keys of older panels (`Rules`, `ServerID`…) are accepted too.
 * Returns null when the payload has no recognisable rule list.
 */
export function parseChainPreview(raw: unknown): ChainRulePlan[] | null {
  if (!raw || typeof raw !== 'object') return null
  const rules = pick(raw as Record<string, unknown>, 'rules', 'Rules')
  if (!Array.isArray(rules)) return null
  return rules
    .filter((r): r is Record<string, unknown> => !!r && typeof r === 'object')
    .map((r) => {
      const str = (...k: string[]) => {
        const v = pick(r, ...k)
        return typeof v === 'string' ? v : ''
      }
      const num = (...k: string[]) => {
        const v = pick(r, ...k)
        return typeof v === 'number' ? v : 0
      }
      const targets = pick(r, 'targets', 'Targets')
      return {
        server_id: str('server_id', 'ServerID'),
        graph_node_id: str('graph_node_id', 'GraphNodeID'),
        edge_key: str('edge_key', 'EdgeKey'),
        name: str('name', 'Name'),
        protocol: str('protocol', 'Protocol'),
        listen_port: num('listen_port', 'ListenPort'),
        targets: Array.isArray(targets) ? (targets as ForwardTarget[]) : [],
        strategy: str('strategy', 'Strategy'),
        engine: str('engine', 'Engine'),
        entry: pick(r, 'entry', 'Entry') === true,
      }
    })
}
