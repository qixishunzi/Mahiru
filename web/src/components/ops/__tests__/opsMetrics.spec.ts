import { describe, expect, it } from 'vitest'
import type { Server } from '@/api/types'
import { buildTaskParams, missingTaskParams, normalizeLogEntries, TASK_KINDS } from '@/api/ops'
import {
  applyMetrics,
  asLiveMetrics,
  emptyRow,
  formatCountdown,
  isTaskTerminal,
  pct,
  pressure,
  rangeWindow,
  refKindResource,
  rowFromServer,
  secondsLeft,
  sortFleet,
} from '../metrics'

describe('fleet metrics', () => {
  it('computes percentages only with a known total', () => {
    expect(pct(50, 200)).toBe(25)
    expect(pct(10, 0)).toBeNull()
    expect(pct(undefined, 100)).toBeNull()
    expect(pct(300, 200)).toBe(100)
  })

  it('reads last_metrics defensively', () => {
    expect(asLiveMetrics(null)).toBeNull()
    expect(asLiveMetrics({})).toBeNull()
    expect(asLiveMetrics({ cpu: 12.5, mem_used: 'x', tcp_conns: 3 })).toEqual({ cpu: 12.5, tcp_conns: 3 })
  })

  it('builds rows from servers and applies live samples', () => {
    const s = {
      id: 'srv_1',
      name: 'tokyo-1',
      status: 'online',
      maintenance: false,
      region: 'JP',
      country_code: 'JP',
      last_heartbeat_at: '2026-11-30T00:00:00Z',
      last_metrics: { cpu: 10, mem_used: 512, mem_total: 1024, disk_used: 1, disk_total: 4, tcp_conns: 5, udp_conns: 2 },
    } as unknown as Server
    const row = rowFromServer(s)
    expect(row.cpu).toBe(10)
    expect(row.mem_pct).toBe(50)
    expect(row.disk_pct).toBe(25)
    expect(row.conns).toBe(7)
    expect(row.rx_rate).toBeNull()
    const next = applyMetrics(row, { cpu: 80, net_rx_rate: 1000 })
    expect(next.cpu).toBe(80)
    expect(next.rx_rate).toBe(1000)
    // unknown fields keep the previous value
    expect(next.mem_pct).toBe(50)
    expect(row.cpu).toBe(10)
  })

  it('sorts with nulls last and computes pressure', () => {
    const a = { ...emptyRow('a', 'a'), cpu: 10, mem_pct: 90 }
    const b = { ...emptyRow('b', 'b'), cpu: 50 }
    const c = emptyRow('c', 'c')
    expect(pressure(a)).toBe(90)
    expect(pressure(c)).toBeNull()
    expect(sortFleet([a, b, c], 'cpu', 'desc').map((r) => r.server_id)).toEqual(['b', 'a', 'c'])
    expect(sortFleet([a, b, c], 'cpu', 'asc').map((r) => r.server_id)).toEqual(['a', 'b', 'c'])
    expect(sortFleet([b, a, c], 'pressure', 'desc').map((r) => r.server_id)).toEqual(['a', 'b', 'c'])
    expect(sortFleet([b, a], 'name', 'asc').map((r) => r.server_id)).toEqual(['a', 'b'])
  })

  it('derives traffic windows', () => {
    const now = Date.parse('2026-11-30T12:00:00Z')
    expect(rangeWindow('24h', now)).toEqual({ from: '2026-11-29T12:00:00.000Z', to: '2026-11-30T12:00:00.000Z', bucket: 'hour' })
    expect(rangeWindow('30d', now).bucket).toBe('day')
  })

  it('counts down registration tokens', () => {
    const now = Date.parse('2026-11-30T12:00:00Z')
    expect(secondsLeft('2026-11-30T12:30:00Z', now)).toBe(1800)
    expect(secondsLeft('2026-11-30T11:00:00Z', now)).toBe(0)
    expect(secondsLeft(null, now)).toBe(0)
    expect(formatCountdown(1800)).toBe('30:00')
    expect(formatCountdown(65)).toBe('01:05')
  })

  it('classifies task states and reference kinds', () => {
    expect(isTaskTerminal('succeeded')).toBe(true)
    expect(isTaskTerminal('running')).toBe(false)
    expect(isTaskTerminal(undefined)).toBe(false)
    expect(refKindResource('server')).toBe('servers')
    expect(refKindResource('forward_rule')).toBe('forward-rules')
    expect(refKindResource('nodes')).toBe('nodes')
    expect(refKindResource('weird')).toBeNull()
  })
})

describe('task params', () => {
  const traceroute = TASK_KINDS.find((k) => k.kind === 'diag.traceroute')!.params

  it('drops empty values and converts integers', () => {
    expect(buildTaskParams(traceroute, { target: ' 1.1.1.1 ', max_hops: '20' })).toEqual({ target: '1.1.1.1', max_hops: 20 })
    expect(buildTaskParams(traceroute, { target: 'a', max_hops: '' })).toEqual({ target: 'a' })
  })

  it('reports missing required params', () => {
    expect(missingTaskParams(traceroute, {})).toEqual(['target'])
    expect(missingTaskParams(traceroute, { target: '  ' })).toEqual(['target'])
    expect(missingTaskParams(traceroute, { target: 'x' })).toEqual([])
  })
})

describe('panel log normalisation', () => {
  it('accepts arrays, wrapped lists and plain lines', () => {
    expect(normalizeLogEntries([{ level: 'INFO', msg: 'a' }])).toEqual([{ level: 'INFO', msg: 'a' }])
    expect(normalizeLogEntries({ entries: [{ msg: 'b' }] })).toEqual([{ msg: 'b' }])
    expect(normalizeLogEntries({ lines: ['x'] })).toEqual([{ message: 'x' }])
    expect(normalizeLogEntries(null)).toEqual([])
    expect(normalizeLogEntries({ nothing: true })).toEqual([])
  })
})
