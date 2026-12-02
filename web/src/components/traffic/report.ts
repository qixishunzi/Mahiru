import type { ThemeMode } from '@/theme/palette'
import { palettes } from '@/theme/palette'
import type { DayRange, TrafficParts } from '@/api/report'

// 流量统计 helpers: day ranges, what traffic was (colours), shares, CSV.

export type RangePreset = 'month' | '30d' | 'lastMonth'
export const RANGE_PRESETS: RangePreset[] = ['month', '30d', 'lastMonth']

const ymd = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`

/** The local days of a preset, `now` included where it applies. */
export function presetRange(p: RangePreset, now = new Date()): DayRange {
  const y = now.getFullYear()
  const m = now.getMonth()
  switch (p) {
    case 'month':
      return { from: ymd(new Date(y, m, 1)), to: ymd(now) }
    case 'lastMonth':
      return { from: ymd(new Date(y, m - 1, 1)), to: ymd(new Date(y, m, 0)) }
    default:
      return { from: ymd(new Date(y, m, now.getDate() - 29)), to: ymd(now) }
  }
}

/** [start, end] timestamps of a range for a date-range picker, and back. */
export function rangeToTs(r: DayRange): [number, number] {
  const p = (s: string) => {
    const [y, mo, d] = s.split('-').map(Number)
    return new Date(y!, mo! - 1, d!).getTime()
  }
  return [p(r.from), p(r.to)]
}
export function tsToRange(v: [number, number]): DayRange {
  return { from: ymd(new Date(v[0])), to: ymd(new Date(v[1])) }
}

/** Number of days in a range. */
export function rangeDays(r: DayRange): number {
  const [a, b] = rangeToTs(r)
  return Math.round((b - a) / 86_400_000) + 1
}

export const PARTS = ['node', 'link', 'forward', 'probe', 'other'] as const
export type Part = (typeof PARTS)[number]

/** Colour of each kind of traffic; "other" is the neutral rest. */
export function partColor(mode: ThemeMode, part: Part): string {
  const p = palettes[mode]
  return { node: p.series[0], link: p.series[2], forward: p.series[3], probe: p.series[1], other: p.borderStrong }[part]
}

/** value as a whole percentage of total ("—" without a total). */
export function share(value: number, total: number): string {
  if (!total) return '—'
  const v = (value / total) * 100
  return v > 0 && v < 1 ? '<1%' : `${Math.round(v)}%`
}

export function partsTotal(p: TrafficParts): number {
  return p.iface
}

/** Downloads rows as a CSV file. */
export function downloadCsv(name: string, header: string[], rows: (string | number)[][]) {
  const esc = (v: string | number) => {
    const s = String(v)
    return /[",\n]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s
  }
  const text = '﻿' + [header, ...rows].map((r) => r.map(esc).join(',')).join('\n')
  const url = URL.createObjectURL(new Blob([text], { type: 'text/csv;charset=utf-8' }))
  const a = document.createElement('a')
  a.href = url
  a.download = name
  a.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
