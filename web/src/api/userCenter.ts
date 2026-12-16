import { userApi } from './index'
import type {
  Announcement,
  ExternalNode,
  ForwardRule,
  TelegramBindCode,
  TrafficPoint,
  UserEntitlementView,
  UserExitBinding,
  UserExitInput,
  UserForwardInput,
  UserForwardRule,
  UserForwardServer,
  UserNodeView,
  UserSubscriptionView,
} from './types'

/** End-user endpoints (`/api/v1/user`, internal/usercenter). */
export const ucApi = {
  entitlements: (signal?: AbortSignal) =>
    userApi.get<UserEntitlementView[] | null>('/entitlements', undefined, { signal }).then((v) => v ?? []),
  nodes: (signal?: AbortSignal) => userApi.get<UserNodeView[] | null>('/nodes', undefined, { signal }).then((v) => v ?? []),
  subscriptions: (signal?: AbortSignal) =>
    userApi.get<UserSubscriptionView[] | null>('/subscriptions', undefined, { signal }).then((v) => v ?? []),
  resetSubscription: (id: string) => userApi.post<null>(`/subscriptions/${encodeURIComponent(id)}/reset`, {}),
  createSubscription: (name: string, template_ids: Record<string, string>) =>
    userApi.post<{ id: string; name: string }>('/subscriptions', { name, template_ids }),
  renameSubscription: (id: string, name: string) => userApi.patch<null>(`/subscriptions/${encodeURIComponent(id)}`, { name }),
  deleteSubscription: (id: string) => userApi.del(`/subscriptions/${encodeURIComponent(id)}`),
  traffic: (q: { bucket: 'hour' | 'day'; from?: string }, signal?: AbortSignal) =>
    userApi.get<TrafficPoint[] | null>('/traffic/series', q, { signal }).then((v) => v ?? []),
  announcements: (signal?: AbortSignal) =>
    userApi.get<Announcement[] | null>('/announcements', undefined, { signal }).then((v) => v ?? []),
  /** traffic per client IP in the current period */
  trafficIPs: (signal?: AbortSignal) =>
    userApi.get<{ from: string; ips: { ip: string; up: number; down: number; nodes: string[]; last_at: string }[] }>(
      '/traffic/ips',
      undefined,
      { signal },
    ),
  /** marks announcements read (no ids = all) */
  readAnnouncements: (ids?: string[]) => userApi.post<{ read: number }>('/announcements/read', { ids: ids ?? [] }),
  changePassword: (current_password: string, new_password: string) =>
    userApi.post<null>('/password', { current_password, new_password }),
  uploadAvatar: (file: File) => {
    const fd = new FormData()
    fd.append('file', file)
    return userApi.post<{ avatar_version: number }>('/avatar', fd)
  },
  avatarFromUrl: (url: string) => userApi.post<{ avatar_version: number }>('/avatar-url', { url }),
  resetAvatar: () => userApi.del<{ avatar_version: number }>('/avatar'),
  telegramBindCode: () => userApi.post<TelegramBindCode>('/telegram/bind-code', {}),
  forwardServers: (signal?: AbortSignal) =>
    userApi.get<UserForwardServer[] | null>('/forward-servers', undefined, { signal }).then((v) => v ?? []),
  forwardRules: (signal?: AbortSignal) =>
    userApi.get<UserForwardRule[] | null>('/forward-rules', undefined, { signal }).then((v) => v ?? []),
  createForwardRule: (input: UserForwardInput) => userApi.post<ForwardRule>('/forward-rules', input),
  deleteForwardRule: (id: string) => userApi.del(`/forward-rules/${encodeURIComponent(id)}`),
  exitBindings: (signal?: AbortSignal) =>
    userApi.get<UserExitBinding[] | null>('/exit-bindings', undefined, { signal }).then((v) => v ?? []),
  createExitBinding: (input: UserExitInput) => userApi.post<{ ok: boolean }>('/exit-bindings', input),
  deleteExitBinding: (id: string) => userApi.del(`/exit-bindings/${encodeURIComponent(id)}`),
  externalNodes: (signal?: AbortSignal) =>
    userApi.get<ExternalNode[] | null>('/external-nodes', undefined, { signal }).then((v) => v ?? []),
  importExternalNodes: (text: string) => userApi.post<{ created: number; skipped?: number }>('/external-nodes', { text }),
  deleteExternalNode: (id: string) => userApi.del(`/external-nodes/${encodeURIComponent(id)}`),
}
