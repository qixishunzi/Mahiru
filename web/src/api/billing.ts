// Plans, subscriptions, subscription templates and traffic statistics
// (docs/API.md).
import { adminApi, type Query } from './index'
import type {
  ID,
  SubscriptionToken,
  SubscriptionTokenIssued,
  TemplateRenderInput,
  TemplateRenderResult,
  TopRow,
  TrafficDim,
  TrafficPoint,
  UserSubscriptionView,
} from './types'

export type PlanSyncMode = 'new_only' | 'existing'

/**
 * GET /subscriptions/{id}/preview. API.md documents `filtered:[{node,reason}]`;
 * the generator (internal/subscription/format) reports the node by name, so
 * both a name string and a node object are accepted.
 */
export interface SubscriptionPreviewResult {
  content_type: string
  body: string
  filtered: { node: string | { id?: string; name?: string } | null; reason: string }[] | null
  warnings?: string[] | null
  /** Response headers the subscription endpoint would send (Subscription-Userinfo…). */
  headers?: Record<string, string> | null
}

/**
 * GET /subscriptions/{id}/tokens rows. Besides the model fields, active tokens
 * carry `urls` ({auto, <client id>…, short}) built by the panel.
 */
export interface SubscriptionTokenRow extends SubscriptionToken {
  urls?: Record<string, string> | null
}

/** POST /subscriptions/{id}/tokens: API.md `{token,url,short_url}` plus the per-client `urls`. */
export interface RotatedToken extends SubscriptionTokenIssued {
  urls?: Record<string, string> | null
}

/** POST /subscription-templates/{id}/render: API.md `{body}` plus the generator diagnostics. */
export interface TemplateRenderOutput extends TemplateRenderResult {
  filtered?: { node: string; reason: string }[] | null
  warnings?: string[] | null
}

/** POST /plans/{id}/sync result. */
export interface PlanSyncResult {
  updated?: number
  note?: string
}

export interface TrafficWindow {
  from: string
  to: string
  bucket: 'hour' | 'day'
}

export interface SeriesQuery extends TrafficWindow {
  dim: TrafficDim
  id?: string
}

const seg = (id: string) => encodeURIComponent(id)

export const billingApi = {
  syncPlan(id: ID, mode: PlanSyncMode): Promise<PlanSyncResult | null> {
    return adminApi.post<PlanSyncResult | null>(`/plans/${seg(id)}/sync`, { mode })
  },
  async subscriptionTokens(id: ID, signal?: AbortSignal): Promise<SubscriptionTokenRow[]> {
    return (await adminApi.get<SubscriptionTokenRow[] | null>(`/subscriptions/${seg(id)}/tokens`, undefined, { signal })) ?? []
  },
  /** GET /my-subscriptions: the signed-in administrator's own subscriptions with their links. */
  async mySubscriptions(signal?: AbortSignal): Promise<UserSubscriptionView[]> {
    return (await adminApi.get<UserSubscriptionView[] | null>('/my-subscriptions', undefined, { signal })) ?? []
  },
  rotateSubscriptionToken(id: ID): Promise<RotatedToken> {
    return adminApi.post<RotatedToken>(`/subscriptions/${seg(id)}/tokens`, {})
  },
  subscriptionPreview(id: ID, format: string, signal?: AbortSignal): Promise<SubscriptionPreviewResult> {
    return adminApi.get<SubscriptionPreviewResult>(`/subscriptions/${seg(id)}/preview`, { format }, { signal })
  },
  renderTemplate(id: ID, input: TemplateRenderInput): Promise<TemplateRenderOutput> {
    return adminApi.post<TemplateRenderOutput>(`/subscription-templates/${seg(id)}/render`, input)
  },
  async trafficSeries(q: SeriesQuery, signal?: AbortSignal): Promise<TrafficPoint[]> {
    return (await adminApi.get<TrafficPoint[] | null>('/traffic/series', q as unknown as Query, { signal })) ?? []
  },
  async trafficTop(q: { dim: TrafficDim; from: string; to: string; limit?: number }, signal?: AbortSignal): Promise<TopRow[]> {
    return (await adminApi.get<TopRow[] | null>('/traffic/top', q as unknown as Query, { signal })) ?? []
  },
  /** CSV download; `id` narrows the export to one object when set. */
  trafficExport(q: { dim: TrafficDim; from: string; to: string; id?: string }): Promise<Response> {
    return adminApi.raw('GET', '/traffic/export', { query: q as unknown as Query, headers: { Accept: 'text/csv' } })
  },
}
