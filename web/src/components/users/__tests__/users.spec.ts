import { describe, expect, it } from 'vitest'
import type { UserEntitlement } from '@/api/types'
import { entitlementActions, entitlementUsage, sortEntitlements, summarizeEntitlements } from '../entitlement'

function ent(p: Partial<UserEntitlement>): UserEntitlement {
  return {
    id: p.id ?? 'ent_1',
    created_at: p.created_at ?? '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    user_id: 'usr_1',
    plan_id: 'pln_1',
    plan_version: 1,
    snapshot: {
      name: 'P',
      type: 'periodic',
      traffic_bytes: 0,
      unlimited: false,
      speed_up_bps: 0,
      speed_down_bps: 0,
      device_limit: 0,
      conn_limit: 0,
      node_ids: null,
      node_group_ids: null,
      permissions: { dedicated_exit: false, chain_use: false, self_forward_quota: 0, self_route_node_quota: 0, external_import_quota: 0 },
      ratio_num: 1,
      ratio_den: 1,
    },
    priority: 0,
    traffic_limit: 0,
    unlimited: false,
    used_up: 0,
    used_down: 0,
    starts_at: '2026-01-01T00:00:00Z',
    expires_at: null,
    reset: { kind: 'monthly', day: 1 },
    next_reset_at: null,
    last_reset_at: null,
    status: 'active',
    overrides: {},
    remark: '',
    ...p,
  }
}

const GiB = 1024 ** 3

describe('entitlement usage', () => {
  it('computes used, remaining and percentage', () => {
    expect(entitlementUsage(ent({ used_up: GiB, used_down: 3 * GiB, traffic_limit: 8 * GiB }))).toEqual({
      used: 4 * GiB,
      limit: 8 * GiB,
      remaining: 4 * GiB,
      pct: 50,
      unlimited: false,
    })
  })
  it('caps at 100% and never goes negative', () => {
    const u = entitlementUsage(ent({ used_down: 9 * GiB, traffic_limit: 8 * GiB }))
    expect(u.pct).toBe(100)
    expect(u.remaining).toBe(0)
    expect(entitlementUsage(ent({ used_down: 1, traffic_limit: 0 })).pct).toBe(100)
  })
  it('handles unlimited entitlements', () => {
    expect(entitlementUsage(ent({ unlimited: true, used_up: 5 }))).toEqual({
      used: 5,
      limit: 0,
      remaining: null,
      pct: null,
      unlimited: true,
    })
  })
})

describe('entitlement actions', () => {
  it('offers actions by status', () => {
    expect(entitlementActions('active')).toContain('suspend')
    expect(entitlementActions('suspended')).toEqual(['resume', 'cancel'])
    expect(entitlementActions('cancelled')).toEqual([])
    expect(entitlementActions('expired')).toContain('renew')
  })
})

describe('entitlement summary', () => {
  it('sums usage and finds the latest expiry', () => {
    const s = summarizeEntitlements([
      ent({ id: 'a', traffic_limit: 10, used_up: 2, expires_at: '2026-12-01T00:00:00Z' }),
      ent({ id: 'b', traffic_limit: 20, used_down: 3, expires_at: '2027-01-01T00:00:00Z' }),
      ent({ id: 'c', status: 'cancelled', traffic_limit: 100, expires_at: '2030-01-01T00:00:00Z' }),
    ])
    expect(s).toEqual({ active: 2, used: 5, limit: 30, unlimited: false, expiresAt: '2027-01-01T00:00:00.000Z' })
  })
  it('reports never-expiring and unlimited access', () => {
    const s = summarizeEntitlements([ent({ unlimited: true }), ent({ id: 'x', traffic_limit: 5, expires_at: '2026-12-01T00:00:00Z' })])
    expect(s.unlimited).toBe(true)
    expect(s.expiresAt).toBe('never')
    expect(summarizeEntitlements([]).expiresAt).toBeNull()
  })
  it('sorts by priority, expiry (permanent last) and creation', () => {
    const list = sortEntitlements([
      ent({ id: 'perm', priority: 1 }),
      ent({ id: 'late', priority: 1, expires_at: '2027-01-01T00:00:00Z' }),
      ent({ id: 'soon', priority: 1, expires_at: '2026-12-01T00:00:00Z' }),
      ent({ id: 'first', priority: 0 }),
    ])
    expect(list.map((e) => e.id)).toEqual(['first', 'soon', 'late', 'perm'])
  })
})
