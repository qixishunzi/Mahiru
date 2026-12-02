import { describe, expect, it } from 'vitest'
import { liveRows, type Conn } from './trafficLive'

const tg = (id: number, start: number, up: number, down: number): Conn => ({
  id, user_id: 'usr_yuan', username: 'yuan', source: '103.74.192.116', host: '91.108.56.175', port: 443,
  network: 'tcp', node: '广港IX - SS2022', start, up, down,
})

describe('live connections', () => {
  it('merges connections of one user to one destination', () => {
    const prev = [tg(1, 100, 400_000, 150_000_000), tg(2, 100, 400_000, 140_000_000)]
    const cur = [
      tg(1, 100, 467_900, 178_800_000),
      tg(2, 100, 438_700, 167_800_000),
      tg(3, 101, 77_810, 573_600),
      { ...tg(4, 90, 4_880, 19_320), host: 'doh.pub' },
    ]
    const rows = liveRows(cur, prev, 5)
    expect(rows).toHaveLength(2)
    const t = rows.find((r) => r.host === '91.108.56.175')!
    expect(t.count).toBe(3)
    expect(t.up).toBe(467_900 + 438_700 + 77_810)
    expect(t.down).toBe(178_800_000 + 167_800_000 + 573_600)
    expect(t.downRate).toBeCloseTo((28_800_000 + 27_800_000) / 5)
    expect(t.start).toBe(100)
    expect(rows.find((r) => r.host === 'doh.pub')!.count).toBe(1)
  })
  it('keeps other users, sources, ports and nodes apart', () => {
    const cur = [tg(1, 1, 1, 1), { ...tg(2, 1, 1, 1), user_id: 'usr_b' }, { ...tg(3, 1, 1, 1), source: '1.1.1.1' },
      { ...tg(4, 1, 1, 1), port: 80 }, { ...tg(5, 1, 1, 1), node: 'other' }, { ...tg(6, 1, 1, 1), network: 'udp' }]
    expect(liveRows(cur, undefined, 5)).toHaveLength(6)
  })
})
