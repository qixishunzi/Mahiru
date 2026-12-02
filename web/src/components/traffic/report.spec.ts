import { describe, expect, it } from 'vitest'
import { presetRange, rangeDays, share, tsToRange, rangeToTs } from './report'

describe('report ranges', () => {
  const now = new Date(2026, 11, 3, 15, 0) // 2026-12-03
  it('presets', () => {
    expect(presetRange('month', now)).toEqual({ from: '2026-12-01', to: '2026-12-03' })
    expect(presetRange('30d', now)).toEqual({ from: '2026-11-04', to: '2026-12-03' })
    expect(presetRange('lastMonth', now)).toEqual({ from: '2026-11-01', to: '2026-11-30' })
    expect(presetRange('lastMonth', new Date(2026, 0, 10))).toEqual({ from: '2025-12-01', to: '2025-12-31' })
  })
  it('days and picker values', () => {
    expect(rangeDays({ from: '2026-11-04', to: '2026-12-03' })).toBe(30)
    expect(tsToRange(rangeToTs({ from: '2026-02-27', to: '2026-03-02' }))).toEqual({ from: '2026-02-27', to: '2026-03-02' })
  })
  it('shares', () => {
    expect(share(50, 100)).toBe('50%')
    expect(share(1, 1000)).toBe('<1%')
    expect(share(0, 0)).toBe('—')
  })
})
