// Endpoints of the network-resource pages (inbounds, outbounds, nodes,
// node groups, external subscriptions/nodes) and the response shapes they
// consume. Shapes follow docs/API.md; where the backend code returns a
// richer or different shape (checked against internal/*), the types accept
// both so the UI degrades gracefully.

import { adminApi } from './index'
import type {
  AgentTask,
  ExternalImportResult,
  Inbound,
  JSONObject,
  Node,
  NodeProtocolCount,
  RealityCandidate,
  NodeShare,
  Outbound,
  RealityKeys,
} from './types'

/** One listening socket reported by the core compiler (`listen` of the preview). */
export interface ListenSocket {
  Network?: string
  Port?: number
  network?: string
  port?: number
}

/** GET /inbounds/{id}/preview and POST /inbounds/preview. */
export interface InboundPreviewResult {
  core: string
  config: unknown
  listen?: ListenSocket[] | null
}

export interface AllocatePortInput {
  server_id: string
  network: string
  count?: number
}

/** POST /outbounds/{id}/test body (server that runs the probe, optional probe URL). */
export interface OutboundTestInput {
  server_id?: string
  probe_url?: string
}

/** Result written by the agent into AgentTask.result for `outbound.test`. */
export interface OutboundTestTaskResult {
  ok?: boolean
  latency_ms?: number
  egress_ip?: string
  error?: string
}

/** POST /outbounds/landing body. */
export interface LandingRequest {
  name?: string
  entry_server_id?: string
  landing_server_id: string
  inbound_id?: string
  protocol?: string
  address?: string
}

/** API.md documents `{outbound, inbound}`; the current backend returns the Outbound itself. */
export type LandingResponse = Outbound | { outbound: Outbound; inbound?: Inbound | null }

export function landingOutbound(r: LandingResponse): Outbound {
  return 'outbound' in r && r.outbound && typeof r.outbound === 'object' ? r.outbound : (r as Outbound)
}

/** POST /nodes/{id}/sub-nodes body (backend field names). */
export interface SubNodeRequest {
  name: string
  outbound_id?: string
  routing_policy_id?: string
  type?: string
  ratio_num?: number
  ratio_den?: number
  tags?: string[]
  speed_limit_bps?: number
}

export interface LandingOption {
  id: string
  name: string
  country_code: string
  external: boolean
  protocol?: string
  subscription?: string
}

/** POST /nodes/{id}/exits: the node's own exit ("node") or routed sub-nodes ("sub"). */
export interface NodeExitsRequest {
  scope: 'node' | 'sub'
  landing_node_ids?: string[]
  outbound_id?: string
  routing_policy_id?: string
  clear?: boolean
  name?: string
}

export interface RefSummary {
  id: string
  name?: string
  status?: string
  protocol?: string
  port?: number
  kind?: string
  type?: string
}

/** GET /nodes/{id}/relations — every key optional (the backend omits missing relations). */
export interface NodeRelationsView {
  node?: Node | null
  server?: RefSummary | null
  inbound?: RefSummary | null
  outbound?: RefSummary | null
  chain?: RefSummary | null
  parent?: RefSummary | null
  children?: RefSummary[] | null
  groups?: RefSummary[] | null
  plans?: RefSummary[] | null
  subscriptions_count?: number
  users_count?: number
}

export const TERMINAL_TASK_STATUSES = ['succeeded', 'failed', 'cancelled', 'timeout'] as const

export function isTerminalTask(status: string | null | undefined): boolean {
  return !!status && (TERMINAL_TASK_STATUSES as readonly string[]).includes(status)
}

const enc = encodeURIComponent

export const networkApi = {
  // inbounds
  inboundPreview: (id: string) => adminApi.get<InboundPreviewResult>(`/inbounds/${enc(id)}/preview`),
  inboundPreviewUnsaved: (body: JSONObject) => adminApi.post<InboundPreviewResult>('/inbounds/preview', body),
  cloneInbound: (id: string) => adminApi.post<Inbound>(`/inbounds/${enc(id)}/clone`, {}),
  /** GET /node-protocols: nodes per protocol of their terminating inbound (the node page's filter chips). */
  nodeProtocols: async () => (await adminApi.get<NodeProtocolCount[] | null>('/node-protocols')) ?? [],
  allocatePort: (input: AllocatePortInput) => adminApi.post<{ port: number }>('/inbounds/allocate-port', input),
  realityKeys: () => adminApi.post<RealityKeys>('/inbounds/generate-reality-keys', {}),
  /** A certificate for a TLS inbound on the server: a trusted one covering its address, else a self-signed one clients pin. */
  autoCertificate: (serverId: string) =>
    adminApi.post<{ certificate_id: string; name: string; self_signed: boolean; created: boolean }>('/inbounds/auto-certificate', {
      server_id: serverId,
    }),
  /** POST /inbounds/reality-targets: domains the admin owns, probed from the server as REALITY targets ("steal yourself"). */
  realityTargets: async (serverId: string, domains: string[]) =>
    (await adminApi.post<RealityCandidate[] | null>('/inbounds/reality-targets', { server_id: serverId, domains })) ?? [],
  createInbound: (body: JSONObject) => adminApi.post<Inbound>('/inbounds', body),
  updateInbound: (id: string, patch: JSONObject) => adminApi.patch<Inbound>(`/inbounds/${enc(id)}`, patch),
  getInbound: (id: string) => adminApi.get<Inbound>(`/inbounds/${enc(id)}`),

  // outbounds
  testOutbound: (id: string, input: OutboundTestInput) => adminApi.post<AgentTask>(`/outbounds/${enc(id)}/test`, input),
  landing: (input: LandingRequest) => adminApi.post<LandingResponse>('/outbounds/landing', input),
  importOutbounds: (text: string) => adminApi.post<Outbound[] | null>('/outbounds/import', { text }),
  rotateLink: (id: string) => adminApi.post<null>(`/outbounds/${enc(id)}/rotate-link`, {}),

  // nodes
  /** Relay node: forward chain entry → relays → landing node, deployed; `node` is null until every server applied it. */
  createRelayNode: (input: {
    target_node_id?: string
    target_address?: string
    target_port?: number
    protocol?: 'tcp' | 'udp' | 'both'
    server_ids: string[]
    listen_port?: number
    name?: string
    /** Nodes on the same inbound moved onto the entry as well (see relatedNodes). */
    related_node_ids?: string[]
    /** Reverse tunnel: the landing server dials a WireGuard tunnel to the last relay server. */
    via_tunnel?: boolean
  }) =>
    adminApi.post<{
      chain_id: string
      node: Node | null
      entry: string
      tunnel?: { id: string; name: string; udp_port: number; target_address: string }
    }>('/nodes/relay', input),
  nodeShare: (id: string, userId: string) => adminApi.get<NodeShare>(`/nodes/${enc(id)}/share`, { user_id: userId }),
  subNode: (id: string, input: SubNodeRequest) => adminApi.post<Node>(`/nodes/${enc(id)}/sub-nodes`, input),
  /** Nodes sharing the node's inbound (its parent, routed sub-nodes) that can follow a relay together. */
  relatedNodes: (id: string) =>
    adminApi.get<{ id: string; name: string; parent_node_id: string | null; country_code: string }[] | null>(`/nodes/${enc(id)}/related`),
  landingOptions: (id: string) => adminApi.get<LandingOption[]>(`/nodes/${enc(id)}/landing-options`),
  nodeExits: (id: string, input: NodeExitsRequest) => adminApi.post<{ node?: Node; nodes?: Node[] }>(`/nodes/${enc(id)}/exits`, input),
  nodeRelations: (id: string) => adminApi.get<NodeRelationsView>(`/nodes/${enc(id)}/relations`),
  groupMembers: (id: string) => adminApi.get<Node[] | null>(`/node-groups/${enc(id)}/members`),

  // external
  syncExternalSubscription: (id: string) => adminApi.post<unknown>(`/external-subscriptions/${enc(id)}/sync`, {}),
  importExternalNodes: (text: string, subscriptionId?: string) =>
    adminApi.post<ExternalImportResult>('/external-nodes/import', {
      text,
      ...(subscriptionId ? { subscription_id: subscriptionId } : {}),
    }),

  // tasks (generic read-only resource)
  getTask: (id: string, signal?: AbortSignal) => adminApi.get<AgentTask>(`/tasks/${enc(id)}`, undefined, { signal }),
}
