// Entitlement maths shared by the user detail page (docs/TRAFFIC.md).
import type { UserEntitlement } from '@/api/types'
import type { EntitlementAction } from '@/api/users'
import { parseDate } from '@/utils/format'

export interface Usage {
  used: number
  limit: number
  /** Remaining billed bytes; null when unlimited. */
  remaining: number | null
  /** Used share 0–100; null when unlimited. */
  pct: number | null
  unlimited: boolean
}

export function entitlementUsage(e: Pick<UserEntitlement, 'used_up' | 'used_down' | 'traffic_limit' | 'unlimited'>): Usage {
  const used = Math.max(0, (e.used_up ?? 0) + (e.used_down ?? 0))
  if (e.unlimited) return { used, limit: 0, remaining: null, pct: null, unlimited: true }
  const limit = Math.max(0, e.traffic_limit ?? 0)
  const remaining = Math.max(0, limit - used)
  const pct = limit > 0 ? Math.min(100, (used / limit) * 100) : used > 0 ? 100 : 0
  return { used, limit, remaining, pct, unlimited: false }
}

/** Actions that make sense for an entitlement in a given status. */
export function entitlementActions(status: string): EntitlementAction[] {
  switch (status) {
    case 'active':
      return ['renew', 'add-traffic', 'reset-traffic', 'suspend', 'cancel']
    case 'exhausted':
      return ['add-traffic', 'reset-traffic', 'renew', 'suspend', 'cancel']
    case 'expired':
      return ['renew', 'cancel']
    case 'suspended':
      return ['resume', 'cancel']
    case 'pending':
      return ['cancel']
    default:
      return []
  }
}

export interface EntitlementSummary {
  active: number
  used: number
  /** Sum of quotas of active, limited entitlements. */
  limit: number
  /** True when any active entitlement is unlimited. */
  unlimited: boolean
  /** Latest expiry among active entitlements; null = none active; 'never' = an active one never expires. */
  expiresAt: string | 'never' | null
}

/**
 * Multi-plan rules: access lasts until the latest active expiry; quotas are
 * independent and are summed for display only.
 */
export function summarizeEntitlements(list: readonly UserEntitlement[]): EntitlementSummary {
  const active = list.filter((e) => e.status === 'active' || e.status === 'exhausted')
  const out: EntitlementSummary = { active: 0, used: 0, limit: 0, unlimited: false, expiresAt: null }
  let latest = -Infinity
  let never = false
  for (const e of active) {
    if (e.status === 'active') out.active++
    const u = entitlementUsage(e)
    out.used += u.used
    if (u.unlimited) out.unlimited = true
    else out.limit += u.limit
    const d = parseDate(e.expires_at)
    if (!d) never = true
    else latest = Math.max(latest, d.getTime())
  }
  if (never) out.expiresAt = 'never'
  else if (Number.isFinite(latest)) out.expiresAt = new Date(latest).toISOString()
  return out
}

/** Sort order used for display: priority asc, then expiry asc (permanent last), then created. */
export function sortEntitlements<T extends UserEntitlement>(list: readonly T[]): T[] {
  const exp = (e: T) => parseDate(e.expires_at)?.getTime() ?? Number.POSITIVE_INFINITY
  return [...list].sort(
    (a, b) =>
      (a.priority ?? 0) - (b.priority ?? 0) ||
      exp(a) - exp(b) ||
      (parseDate(a.created_at)?.getTime() ?? 0) - (parseDate(b.created_at)?.getTime() ?? 0),
  )
}
