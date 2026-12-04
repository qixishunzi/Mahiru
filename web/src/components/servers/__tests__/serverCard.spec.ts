import { describe, expect, it } from 'vitest'
import type { Server } from '@/api/types'
import { cardFromServer, countByStatus, filterCards, quotaPercent, syncState, withMetrics, xrayRuntime, xrayVersion } from '../serverCard'

function server(patch: Partial<Server> = {}): Server {
  return {
    id: 'srv_1',
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    name: 'tokyo-1',
    group_id: null,
    tags: [],
    roles: [],
    remark: '',
    region: 'Tokyo',
    country_code: 'JP',
    status: 'online',
    maintenance: false,
    comm_address: '',
    public_ipv4: '',
    public_ipv6: '',
    port_range_start: 20000,
    port_range_end: 40000,
    bandwidth_mbps: 0,
    monthly_quota_bytes: 0,
    quota_reset_day: 1,
    quota_used_bytes: 0,
    quota_cycle_start: null,
    expire_at: null,
    renew_note: '',
    agent_version: '',
    hostname: '',
    os: '',
    kernel: '',
    arch: '',
    cpu_model: '',
    cpu_cores: 0,
    mem_total: 0,
    disk_total: 0,
    boot_time: null,
    connected_via: '',
    connected_at: null,
    last_heartbeat_at: null,
    desired_revision: 0,
    desired_digest: '',
    applied_revision: 0,
    applied_digest: '',
    last_apply_error: '',
    capabilities: null,
    last_metrics: null,
    offline_grace_sec: 0,
    ...patch,
  } as Server
}

describe('server cards', () => {
  it('leaves unreported metrics empty instead of guessing', () => {
    const c = cardFromServer(server())
    expect(c.cpu).toBeNull()
    expect(c.mem_pct).toBeNull()
    expect(c.disk_pct).toBeNull()
    expect(c.rx_rate).toBeNull()
    expect(c.tx_rate).toBeNull()
    expect(c.quota_pct).toBeNull()
    expect(c.expire_days).toBeNull()
  })

  it('shows the address clients use and the quota reset day', () => {
    expect(cardFromServer(server({ comm_address: 'node.example.com', public_ipv4: '203.0.113.9' })).address).toBe('node.example.com')
    expect(cardFromServer(server({ comm_address: '', public_ipv4: '203.0.113.9' })).address).toBe('203.0.113.9')
    expect(cardFromServer(server({ quota_reset_day: 13 })).quota_reset_day).toBe(13)
  })

  it('derives usage from the last metrics sample', () => {
    const c = cardFromServer(
      server({
        last_metrics: { cpu: 12.5, mem_used: 512, mem_total: 2048, disk_used: 30, disk_total: 120, net_rx_rate: 1000, net_tx_rate: 0 },
      }),
    )
    expect(c.cpu).toBe(12.5)
    expect(c.mem_pct).toBe(25)
    expect(c.disk_pct).toBe(25)
    expect(c.rx_rate).toBe(1000)
    expect(c.tx_rate).toBe(0)
  })

  it('computes the period quota only when a quota is set', () => {
    expect(quotaPercent(50, 200)).toBe(25)
    expect(quotaPercent(50, 0)).toBeNull()
    expect(quotaPercent(500, 200)).toBe(100)
    const c = cardFromServer(server({ quota_used_bytes: 10, monthly_quota_bytes: 40 }))
    expect(c.quota_pct).toBe(25)
    expect(c.quota_total).toBe(40)
  })

  it('counts days until expiry', () => {
    const now = Date.parse('2026-03-01T00:00:00Z')
    expect(cardFromServer(server({ expire_at: '2026-03-11T00:00:00Z' }), now).expire_days).toBe(10)
    expect(cardFromServer(server({ expire_at: '2026-02-27T00:00:00Z' }), now).expire_days).toBeLessThan(0)
  })

  it('reads the Xray version from the agent capabilities', () => {
    expect(xrayVersion(server())).toBe('')
    expect(xrayVersion(server({ capabilities: { cores: {} } as unknown as Server['capabilities'] }))).toBeNull()
    expect(
      xrayVersion(server({ capabilities: { cores: { xray: { installed: true, version: '25.1.30' } } } as unknown as Server['capabilities'] })),
    ).toBe('25.1.30')
    expect(xrayVersion(server({ capabilities: { cores: { xray: { installed: false } } } as unknown as Server['capabilities'] }))).toBeNull()
  })

  it('reads the Xray runtime state from the core status in the metrics', () => {
    expect(xrayRuntime(server())).toBeNull()
    expect(xrayRuntime(server({ last_metrics: { cpu: 1, cores: null } }))).toBeNull()
    expect(xrayRuntime(server({ last_metrics: { cores: [{ kind: 'xray', running: true, version: '25.1.30' }] } }))).toEqual({
      running: true,
      version: '25.1.30',
      error: '',
      stopped: false,
    })
    expect(xrayRuntime(server({ last_metrics: { cores: [{ kind: 'xray', running: false, error: 'exit 1' }] } }))).toEqual({
      running: false,
      version: '',
      error: 'exit 1',
      stopped: false,
    })
    expect(xrayRuntime(server({ last_metrics: { cores: [{ kind: 'xray', running: false, stopped: true }] } }))?.stopped).toBe(true)
  })

  it('reports configuration sync', () => {
    expect(syncState(server())).toBe('unknown')
    expect(syncState(server({ desired_revision: 3, applied_revision: 3 }))).toBe('synced')
    expect(syncState(server({ desired_revision: 4, applied_revision: 3 }))).toBe('pending')
    expect(syncState(server({ desired_revision: 4, applied_revision: 3, last_apply_error: 'x' }))).toBe('failed')
  })

  it('merges live samples and marks the server online', () => {
    const s = server({ status: 'offline', last_metrics: { cpu: 1, mem_total: 100 } })
    const next = withMetrics(s, { cpu: 50, mem_used: 50 })
    expect(next.status).toBe('online')
    expect(next.last_metrics).toEqual({ cpu: 50, mem_total: 100, mem_used: 50 })
    expect(withMetrics(s, {})).toBe(s)
    expect(withMetrics(s, null)).toBe(s)
  })

  it('filters, searches and orders cards', () => {
    const cards = [
      cardFromServer(server({ id: 'srv_a', name: 'b-online', status: 'online' })),
      cardFromServer(server({ id: 'srv_b', name: 'a-offline', status: 'offline', region: 'Frankfurt', country_code: 'DE' })),
      cardFromServer(server({ id: 'srv_c', name: 'c-pending', status: 'pending' })),
    ]
    expect(filterCards(cards, '', 'all').map((c) => c.id)).toEqual(['srv_b', 'srv_c', 'srv_a'])
    expect(filterCards(cards, 'frank', 'all').map((c) => c.id)).toEqual(['srv_b'])
    expect(filterCards(cards, 'de', 'all').map((c) => c.id)).toEqual(['srv_b'])
    expect(filterCards(cards, '', 'online').map((c) => c.id)).toEqual(['srv_a'])
    expect(countByStatus(cards)).toEqual({ all: 3, online: 1, offline: 1, other: 1 })
  })
})
