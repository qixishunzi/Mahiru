import { describe, expect, it } from 'vitest'
import type { DashboardSummary } from '@/api/types'
import { attentionItems, quotaTone, rankShare } from '../attention'
import { movingAverage } from '@/components/charts/options'

const base = (): DashboardSummary =>
  ({
    users: { total: 3, active: 3, disabled: 0, banned: 0, expired: 0, exhausted: 0 },
    servers: { total: 2, online: 2, offline: 0, pending: 0, error: 0, maintenance: 0 },
    nodes: { total: 1, available: 1, unhealthy: 0, maintenance: 0 },
    chains: { total: 0, active: 0, failed: 0 },
    traffic: { rate_up: 0, rate_down: 0, today_up: 0, today_down: 0, month_up: 0, month_down: 0, total_up: 0, total_down: 0 },
    top: { users: [], nodes: [], servers: [], outbounds: [], chains: [] },
    expiring: null,
    resources: [],
    recent_tasks: [],
    recent_events: [],
  }) as unknown as DashboardSummary

describe('server quota tone', () => {
  it('compares the share used with the share of the cycle passed', () => {
    expect(quotaTone({ used: 5, total: 0, elapsed: 0.5 })).toBe('unlimited')
    expect(quotaTone({ used: 40, total: 100, elapsed: 0.5 })).toBe('ok')
    expect(quotaTone({ used: 55, total: 100, elapsed: 0.5 })).toBe('fast')
    expect(quotaTone({ used: 70, total: 100, elapsed: 0.5 })).toBe('early')
    expect(quotaTone({ used: 92, total: 100, elapsed: 0.95 })).toBe('early')
    expect(quotaTone({ used: 100, total: 100, elapsed: 0.2 })).toBe('over')
  })
})

describe('needs attention', () => {
  it('is empty when everything is fine', () => {
    expect(attentionItems(base())).toEqual([])
  })

  it('lists problems most severe first, with names and links', () => {
    const s = base()
    s.servers.offline = 1
    s.nodes.unhealthy = 2
    s.resources = [{ server_id: 'srv_1', name: 'US', status: 'offline' } as never]
    const now = Date.parse('2026-12-10T00:00:00Z')
    s.expiring = [
      { id: 'srv_2', name: 'JP', kind: 'server', expire_at: '2026-12-12T00:00:00Z' },
      { id: 'crt_1', name: 'old.example.com', kind: 'certificate', expire_at: '2026-12-01T00:00:00Z' },
    ]
    s.server_quota = [{ id: 'srv_3', name: 'HK', status: 'online', used: 100, total: 100, elapsed: 0.4, cycle_from: '', cycle_to: '', rate_down: 0 }]
    const items = attentionItems(s, now)
    expect(items.map((i) => i.key)).toEqual(['serversOffline', 'quotaOver', 'expired', 'nodesUnhealthy', 'expiring'])
    expect(items[0]).toMatchObject({ count: 1, names: ['US'], severity: 'bad' })
    expect(items[2]).toMatchObject({ names: ['old.example.com'], to: { name: 'certificates' } })
    expect(items[4]).toMatchObject({ names: ['JP'], severity: 'warn' })
  })
})

describe('rankings and averages', () => {
  it('reports what share of all traffic the listed rows make up', () => {
    expect(rankShare([{ up: 10, down: 30 }], 80)).toBe(50)
    expect(rankShare([{ up: 10, down: 30 }], 0)).toBeNull()
  })

  it('averages the trailing 7 days', () => {
    const avg = movingAverage([7, 7, 7, 7, 7, 7, 7, 14])
    expect(avg[0]).toBe(7)
    expect(avg[7]).toBe(8)
  })
})
