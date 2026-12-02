import { adminApi } from './index'
import { resourceApi } from './resources'
import type { RouteAction, RoutingAnalysis, RoutingIssue, RoutingPolicy, RoutingRule, SimulateInput } from './types'

// Routing endpoints (docs/API.md "路由").

/** One evaluated rule of a simulation (the backend adds index and scope). */
export interface SimTraceStep {
  index?: number
  policy_id?: string
  rule_id?: string
  rule_name: string
  scope?: string
  matched: boolean
  reason: string
}

/**
 * POST /routing/simulate. API.md describes `action` as a RouteAction; the
 * backend simulator reports the compiled outbound tag (or "block") as a
 * string plus `action_name` and compile `issues`, so both forms are accepted.
 */
export interface SimulateResponse {
  action: RouteAction | string | null
  action_name?: string
  matched: SimTraceStep | null
  trace: SimTraceStep[] | null
  issues?: RoutingIssue[] | null
}

/** API.md input plus the connection source accepted by the backend. */
export interface SimulateRequest extends SimulateInput {
  source_ip?: string
  source_port?: number
}

const policyBase = (id: string) => `/routing-policies/${encodeURIComponent(id)}`

export const routingApi = {
  policies(): Promise<RoutingPolicy[]> {
    return resourceApi.all<RoutingPolicy>('routing-policies')
  },
  rules(policyId: string): Promise<RoutingRule[]> {
    return resourceApi.all<RoutingRule>('routing-rules', { policy_id: policyId })
  },
  createPolicy(body: Record<string, unknown>): Promise<RoutingPolicy> {
    return resourceApi.create<RoutingPolicy>('routing-policies', body)
  },
  updatePolicy(id: string, patch: Record<string, unknown>): Promise<RoutingPolicy> {
    return resourceApi.update<RoutingPolicy>('routing-policies', id, patch)
  },
  createRule(body: Record<string, unknown>): Promise<RoutingRule> {
    return resourceApi.create<RoutingRule>('routing-rules', body)
  },
  updateRule(id: string, patch: Record<string, unknown>): Promise<RoutingRule> {
    return resourceApi.update<RoutingRule>('routing-rules', id, patch)
  },
  reorder(policyId: string, ruleIds: string[]): Promise<unknown> {
    return adminApi.post<unknown>(`${policyBase(policyId)}/reorder`, { rule_ids: ruleIds })
  },
  analysis(policyId: string, signal?: AbortSignal): Promise<RoutingAnalysis> {
    return adminApi.get<RoutingAnalysis>(`${policyBase(policyId)}/analysis`, undefined, { signal })
  },
  simulate(input: SimulateRequest): Promise<SimulateResponse> {
    return adminApi.post<SimulateResponse>('/routing/simulate', input)
  },
  preview(serverId: string): Promise<unknown> {
    return adminApi.get<unknown>('/routing/preview', { server_id: serverId })
  },
}

/** GET /servers/{id}/warp — a server's Cloudflare WARP outbound (internal/warp). */
export interface WarpStatus {
  installed: boolean
  outbound_id?: string
  account_type?: string
  plus: boolean
}

export const warpApi = {
  status: (serverId: string) => adminApi.get<WarpStatus>(`/servers/${encodeURIComponent(serverId)}/warp`),
  install: (serverId: string) => adminApi.post<WarpStatus>(`/servers/${encodeURIComponent(serverId)}/warp`, {}),
  license: (serverId: string, license: string) =>
    adminApi.put<WarpStatus>(`/servers/${encodeURIComponent(serverId)}/warp/license`, { license }),
  uninstall: (serverId: string) => adminApi.del(`/servers/${encodeURIComponent(serverId)}/warp`),
}
