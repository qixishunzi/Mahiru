// User management endpoints (docs/API.md "用户 / 套餐 / 订阅", aligned with
// internal/user/module.go).
import { adminApi, publicApi, type Query } from './index'
import type {
  EntitlementInput,
  EntitlementOverrides,
  ID,
  Node,
  Paged,
  TelegramBindCode,
  ResetPolicy,
  TrafficLedger,
  User,
  UserEntitlement,
  UserSelf,
  UserStats,
} from './types'

/** A sign-up link (GET/POST /user-invites); `url` is '' when the panel public URL is not set. */
export interface UserInvite {
  id: ID
  created_at: string
  expires_at: string
  used_at: string | null
  user_id: ID | null
  remark: string
  status: 'active' | 'used' | 'expired'
  path: string
  url: string
}

export interface AcceptInviteResult {
  id: ID
  username: string
  user?: UserSelf
  csrf_token?: string
  traffic_monitor?: boolean
  logged_in?: boolean
}

export const invitesApi = {
  list: () => adminApi.get<UserInvite[]>('/user-invites'),
  create: (input: { expires_hours: number; remark?: string }) => adminApi.post<UserInvite>('/user-invites', input),
  remove: (id: ID) => adminApi.del(`/user-invites/${encodeURIComponent(id)}`),
  /** Public: whether an invite can still be used. */
  check: (token: string) =>
    publicApi.get<{ expires_at: string; site_name: string }>(`/user/auth/invites/${encodeURIComponent(token)}`, undefined, { silent401: true }),
  /** Public: creates the invited account. */
  accept: (token: string, input: { username: string; email?: string; password: string }) =>
    publicApi.post<AcceptInviteResult>(`/user/auth/invites/${encodeURIComponent(token)}`, input, { silent401: true }),
}

/** Full link of an invite (the panel public URL, or this browser's origin). */
export function inviteLink(iv: Pick<UserInvite, 'url' | 'path'>): string {
  return iv.url || (iv.path ? window.location.origin + iv.path : '')
}

/** An entitlement as listed for a user: the backend joins plan name and derived fields. */
export interface EntitlementRow extends UserEntitlement {
  plan_name?: string
  /** Remaining billed bytes (-1 = unlimited) as computed by the panel. */
  remaining?: number
  /** Whether the entitlement currently grants access. */
  usable?: boolean
}

export type EntitlementAction = 'renew' | 'add-traffic' | 'reset-traffic' | 'cancel' | 'suspend' | 'resume'

/** GET /entitlements/expiring row. */
export interface ExpiringEntitlement {
  entitlement_id: ID
  user_id: ID
  username: string
  plan_name: string
  status: string
  expires_at: string | null
}

/** POST /entitlements/{eid}/{action} body (`days` for renew, `bytes` for add-traffic, optional ledger note). */
export interface EntitlementActionBody {
  days?: number
  bytes?: number
  note?: string
}

/** PATCH /entitlements/{eid} — instance level edits. */
export interface EntitlementPatch {
  priority?: number
  overrides?: EntitlementOverrides
  remark?: string
  reset?: ResetPolicy
}

/** POST /users (custom create; the generic CRUD create is disabled for users). */
export interface CreateUserInput {
  username: string
  email?: string
  /** Optional; the panel generates a random password when empty. */
  password?: string
  group_id?: string
  /** Optional plan assigned right after creation. */
  plan_id?: string
  remark?: string
}

export interface ImportUserResult {
  username: string
  id?: string
  error?: string
}

/** GET /users/{id}/nodes row; `node` may be null and `error` explains a missing share link. */
export interface UserNodeRow {
  node: Node | null
  identity: string
  share_uri: string
  error?: string
}

export interface LedgerQuery {
  user_id?: string
  entitlement_id?: string
  kind?: string
  from?: string
  to?: string
  group?: 'hour'
  sort?: 'traffic'
  page?: number
  page_size?: number
}

const seg = (id: string) => encodeURIComponent(id)

export const usersApi = {
  /** GET /user-stats: the users page summary. */
  stats(signal?: AbortSignal): Promise<UserStats> {
    return adminApi.get<UserStats>('/user-stats', undefined, { signal })
  },
  get(id: ID, signal?: AbortSignal): Promise<User> {
    return adminApi.get<User>(`/users/${seg(id)}`, undefined, { signal })
  },
  /** POST /users/{id}/telegram/bind-code: a one-time code (and t.me link) the user sends to the bot. */
  telegramBindCode(id: ID): Promise<TelegramBindCode> {
    return adminApi.post<TelegramBindCode>(`/users/${seg(id)}/telegram/bind-code`, {})
  },
  /** DELETE /users/{id}/telegram: unbind the user's Telegram (and their administrator's, for an admin's own account). */
  telegramUnbind(id: ID): Promise<null> {
    return adminApi.del<null>(`/users/${seg(id)}/telegram`)
  },
  create(input: CreateUserInput): Promise<User> {
    return adminApi.post<User>('/users', input)
  },
  update(id: ID, patch: Partial<User> & Record<string, unknown>): Promise<User> {
    return adminApi.patch<User>(`/users/${seg(id)}`, patch)
  },
  async importUsers(rows: CreateUserInput[]): Promise<ImportUserResult[]> {
    return (await adminApi.post<ImportUserResult[] | null>('/users/import', rows)) ?? []
  },
  exportCsv(): Promise<Response> {
    return adminApi.raw('GET', '/users/export', { headers: { Accept: 'text/csv' } })
  },
  async entitlements(id: ID, signal?: AbortSignal): Promise<EntitlementRow[]> {
    return (await adminApi.get<EntitlementRow[] | null>(`/users/${seg(id)}/entitlements`, undefined, { signal })) ?? []
  },
  assign(id: ID, input: EntitlementInput & { remark?: string }): Promise<UserEntitlement> {
    return adminApi.post<UserEntitlement>(`/users/${seg(id)}/entitlements`, input)
  },
  entitlementAction(eid: ID, action: EntitlementAction, body?: EntitlementActionBody): Promise<UserEntitlement | null> {
    return adminApi.post<UserEntitlement | null>(`/entitlements/${seg(eid)}/${action}`, body ?? {})
  },
  /** Entitlements ending within `days` or ended in the last 30 days, soonest first (the renewal list). */
  async expiring(days: number, signal?: AbortSignal): Promise<ExpiringEntitlement[]> {
    return (await adminApi.get<ExpiringEntitlement[] | null>('/entitlements/expiring', { days }, { signal })) ?? []
  },
  patchEntitlement(eid: ID, patch: EntitlementPatch): Promise<UserEntitlement> {
    return adminApi.patch<UserEntitlement>(`/entitlements/${seg(eid)}`, patch)
  },
  resetPassword(id: ID, password: string): Promise<null> {
    return adminApi.post<null>(`/users/${seg(id)}/reset-password`, { password })
  },
  resetSubscription(id: ID): Promise<unknown> {
    return adminApi.post<unknown>(`/users/${seg(id)}/reset-subscription`, {})
  },
  rotateCredentials(id: ID): Promise<{ rotated?: number } | null> {
    return adminApi.post<{ rotated?: number } | null>(`/users/${seg(id)}/rotate-credentials`, {})
  },
  async nodes(id: ID, signal?: AbortSignal): Promise<UserNodeRow[]> {
    return (await adminApi.get<UserNodeRow[] | null>(`/users/${seg(id)}/nodes`, undefined, { signal })) ?? []
  },
  ledger(q: LedgerQuery, signal?: AbortSignal): Promise<Paged<TrafficLedger>> {
    return adminApi.page<TrafficLedger>('/traffic/ledger', q as Query, { signal })
  },
  /** Number of users matching a filter (uses the list meta total). */
  async count(filter: Record<string, string>, signal?: AbortSignal): Promise<number> {
    const r = await adminApi.page<User>('/users', { ...filter, page: 1, page_size: 1 }, { signal })
    return r.meta.total
  },
}
