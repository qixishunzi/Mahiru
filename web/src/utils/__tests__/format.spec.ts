import { describe, expect, it } from 'vitest'
import {
  BYTE_INPUT_UNITS,
  bestScale,
  daysUntil,
  formatBits,
  formatBytes,
  formatDateTime,
  formatDuration,
  formatLatency,
  formatLimitRate,
  formatPercent,
  formatRate,
  formatRatio,
  formatRelative,
  humanize,
  parseDate,
  pickUnit,
  RATE_INPUT_UNITS,
} from '../format'

describe('formatBytes', () => {
  it('scales with binary units', () => {
    expect(formatBytes(0)).toBe('0 B')
    expect(formatBytes(1023)).toBe('1023 B')
    expect(formatBytes(1024)).toBe('1 KB')
    expect(formatBytes(1536)).toBe('1.5 KB')
    expect(formatBytes(1024 ** 3 * 2.25)).toBe('2.25 GB')
    expect(formatBytes(1024 ** 4 * 150)).toBe('150 TB')
  })
  it('handles null and negatives', () => {
    expect(formatBytes(null)).toBe('—')
    expect(formatBytes(undefined)).toBe('—')
    expect(formatBytes(-2048)).toBe('-2 KB')
  })
})

describe('rates', () => {
  it('formats bytes per second', () => {
    expect(formatRate(0)).toBe('0 B/s')
    expect(formatRate(1024 * 1024 * 3.5)).toBe('3.5 MB/s')
  })
  it('formats bits per second', () => {
    expect(formatBits(125_000)).toBe('1 Mbps')
    expect(formatBits(125)).toBe('1 Kbps')
    expect(formatBits(null)).toBe('—')
  })
})

describe('formatRatio', () => {
  it('formats rational ratios', () => {
    expect(formatRatio(1, 1)).toBe('1×')
    expect(formatRatio(3, 2)).toBe('1.5×')
    expect(formatRatio(1, 3)).toBe('0.333×')
    expect(formatRatio(0, 1)).toBe('0×')
    expect(formatRatio(1, 0)).toBe('—')
    expect(formatRatio(null, null)).toBe('1×')
  })
})

describe('formatDuration', () => {
  it('formats compact durations', () => {
    expect(formatDuration(0)).toBe('0s')
    expect(formatDuration(59)).toBe('59s')
    expect(formatDuration(61)).toBe('1m 1s')
    expect(formatDuration(3600)).toBe('1h')
    expect(formatDuration(90061)).toBe('1d 1h')
    expect(formatDuration(259200)).toBe('3d')
    expect(formatDuration(null)).toBe('—')
  })
})

describe('misc', () => {
  it('formats latency and percent', () => {
    expect(formatLatency(5.25)).toBe('5.3 ms')
    expect(formatLatency(120)).toBe('120 ms')
    expect(formatLatency(1500)).toBe('1.5 s')
    expect(formatLatency(-1)).toBe('—')
    expect(formatPercent(45.678)).toBe('45.7%')
    expect(formatPercent(0.5, false)).toBe('50%')
  })
  it('treats Go zero time as unset', () => {
    expect(parseDate('0001-01-01T00:00:00Z')).toBeNull()
    expect(formatDateTime('0001-01-01T00:00:00Z')).toBe('—')
    expect(formatDateTime(null)).toBe('—')
  })
  it('formats relative time', () => {
    const now = Date.parse('2026-11-30T12:00:00Z')
    expect(formatRelative('2026-11-30T11:57:00Z', 'en', now)).toBe('3 minutes ago')
    expect(formatRelative('2026-12-02T12:00:00Z', 'en', now)).toBe('in 2 days')
    expect(formatRelative(null, 'en', now)).toBe('—')
  })
  it('computes days until', () => {
    const now = Date.parse('2026-11-30T00:00:00Z')
    expect(daysUntil('2026-12-10T00:00:00Z', now)).toBe(10)
    expect(daysUntil(null, now)).toBeNull()
  })
  it('humanizes field names and picks units', () => {
    expect(humanize('listen_port')).toBe('Listen port')
    expect(pickUnit(1024 ** 3 * 100, BYTE_INPUT_UNITS).label).toBe('GB')
    expect(pickUnit(1024 ** 2 * 1500, BYTE_INPUT_UNITS).label).toBe('MB')
    expect(pickUnit(0, BYTE_INPUT_UNITS).label).toBe('MB')
    expect(bestScale(107374182400, BYTE_INPUT_UNITS).label).toBe('GB')
    expect(bestScale(1024 ** 4 * 2, BYTE_INPUT_UNITS).label).toBe('TB')
    expect(bestScale(100_000_000, RATE_INPUT_UNITS).label).toBe('Mbps')
  })
})

describe('limit rates (*_bps are bits per second)', () => {
  it('formats bit rates with decimal units', () => {
    expect(formatLimitRate(0)).toBe('∞')
    expect(formatLimitRate(100_000_000)).toBe('100 Mbps')
    expect(formatLimitRate(1_500_000_000)).toBe('1.5 Gbps')
  })
  it('input units are bits per second', () => {
    expect(RATE_INPUT_UNITS.find((u) => u.label === 'Mbps')?.factor).toBe(1_000_000)
  })
})
