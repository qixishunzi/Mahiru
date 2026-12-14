// Pure formatting helpers. Units: traffic and sizes are integer bytes; measured
// rates (`*_rate`) are bytes per second; configured limits (`*_bps`) are bits
// per second (network convention, matches the backend); ratios are num/den pairs.

const BYTE_UNITS = ['B', 'KB', 'MB', 'GB', 'TB', 'PB', 'EB'] as const
const RATE_UNITS = ['B/s', 'KB/s', 'MB/s', 'GB/s', 'TB/s'] as const
const BIT_UNITS = ['bps', 'Kbps', 'Mbps', 'Gbps', 'Tbps'] as const

function trimNumber(n: number, precision: number): string {
  const s = n.toFixed(precision)
  return s.includes('.') ? s.replace(/\.?0+$/, '') : s
}

function scale(value: number, base: number, units: readonly string[], precision: number): string {
  if (!Number.isFinite(value)) return '—'
  const neg = value < 0
  let v = Math.abs(value)
  let i = 0
  while (v >= base && i < units.length - 1) {
    v /= base
    i++
  }
  const p = i === 0 ? 0 : v >= 100 ? Math.min(precision, 1) : precision
  return `${neg ? '-' : ''}${trimNumber(v, p)} ${units[i]}`
}

/** 1536 → "1.5 KB" (binary multiples, written KB / MB / GB). */
export function formatBytes(bytes: number | null | undefined, precision = 2): string {
  if (bytes === null || bytes === undefined) return '—'
  return scale(bytes, 1024, BYTE_UNITS, precision)
}

/** Bytes per second → "1.5 MB/s". */
export function formatRate(bytesPerSec: number | null | undefined, precision = 2): string {
  if (bytesPerSec === null || bytesPerSec === undefined) return '—'
  return scale(bytesPerSec, 1024, RATE_UNITS, precision)
}

/** Bytes per second rendered as bits per second (decimal) → "12 Mbps". */
export function formatBits(bytesPerSec: number | null | undefined, precision = 2): string {
  if (bytesPerSec === null || bytesPerSec === undefined) return '—'
  return scale(bytesPerSec * 8, 1000, BIT_UNITS, precision)
}

/** A `*_bps` limit (bits per second) where 0 means "unlimited / inherit" → "100 Mbps". */
export function formatLimitRate(bitsPerSec: number | null | undefined, zeroLabel = '∞'): string {
  if (!bitsPerSec) return zeroLabel
  return scale(bitsPerSec, 1000, BIT_UNITS, 2)
}

/** Rational ratio "num/den" → "1.5×"; invalid denominators render as "—". */
export function formatRatio(num: number | null | undefined, den: number | null | undefined, precision = 3): string {
  const n = num ?? 1
  const d = den ?? 1
  if (!d) return '—'
  return `${trimNumber(n / d, precision)}×`
}

/** Seconds → compact duration "2d 3h", "4m 10s", "0s". */
export function formatDuration(seconds: number | null | undefined, parts = 2): string {
  if (seconds === null || seconds === undefined || !Number.isFinite(seconds)) return '—'
  let s = Math.max(0, Math.floor(Math.abs(seconds)))
  if (s === 0) return '0s'
  const units: [string, number][] = [
    ['d', 86400],
    ['h', 3600],
    ['m', 60],
    ['s', 1],
  ]
  const out: string[] = []
  for (const [label, size] of units) {
    if (s >= size) {
      const q = Math.floor(s / size)
      s -= q * size
      out.push(`${q}${label}`)
      if (out.length >= parts) break
    } else if (out.length) {
      // keep units contiguous: "1d 0h" is not useful, stop at the first gap
      break
    }
  }
  return out.join(' ')
}

/** Milliseconds → "12 ms" / "1.2 s". */
/** A node's last check: "< 1 ms" for a healthy check under a millisecond, "—" before any check or when it failed. */
export function formatNodeLatency(n: { health?: string; health_at?: string | null; latency_ms?: number | null }): string {
  if (!n.health_at) return '—'
  const ms = Number(n.latency_ms ?? 0)
  if (ms > 0) return formatLatency(ms)
  return n.health === 'healthy' ? '< 1 ms' : '—'
}

export function formatLatency(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || ms < 0) return '—'
  if (ms === 0) return '0 ms'
  if (ms < 1000) return `${trimNumber(ms, ms < 10 ? 1 : 0)} ms`
  return `${trimNumber(ms / 1000, 2)} s`
}

/** 0.4567 → "45.7%" (fraction) or 45.67 → "45.7%" (already percent with isPercent). */
export function formatPercent(value: number | null | undefined, isPercent = true, precision = 1): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return '—'
  const v = isPercent ? value : value * 100
  return `${trimNumber(v, precision)}%`
}

/** Integer with thousands separators. */
export function formatNumber(n: number | null | undefined, locale?: string): string {
  if (n === null || n === undefined || !Number.isFinite(n)) return '—'
  return new Intl.NumberFormat(locale).format(n)
}

export function parseDate(v: string | number | Date | null | undefined): Date | null {
  if (v === null || v === undefined || v === '') return null
  const d = v instanceof Date ? v : new Date(v)
  if (Number.isNaN(d.getTime())) return null
  // Go zero time "0001-01-01T00:00:00Z" means "unset".
  if (d.getUTCFullYear() <= 1) return null
  return d
}

/** Absolute local date-time "2026-11-30 14:05:09". */
export function formatDateTime(v: string | number | Date | null | undefined, withSeconds = true): string {
  const d = parseDate(v)
  if (!d) return '—'
  const p = (n: number) => String(n).padStart(2, '0')
  const base = `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
  return withSeconds ? `${base}:${p(d.getSeconds())}` : base
}

export function formatDate(v: string | number | Date | null | undefined): string {
  const d = parseDate(v)
  if (!d) return '—'
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`
}

/** Relative time "3 minutes ago" / "in 2 days" using Intl.RelativeTimeFormat. */
export function formatRelative(
  v: string | number | Date | null | undefined,
  locale = 'en',
  now: number = Date.now(),
): string {
  const d = parseDate(v)
  if (!d) return '—'
  const diff = (d.getTime() - now) / 1000
  const abs = Math.abs(diff)
  const rtf = new Intl.RelativeTimeFormat(locale, { numeric: 'auto' })
  const table: [Intl.RelativeTimeFormatUnit, number][] = [
    ['year', 31536000],
    ['month', 2592000],
    ['week', 604800],
    ['day', 86400],
    ['hour', 3600],
    ['minute', 60],
  ]
  for (const [unit, size] of table) {
    if (abs >= size) return rtf.format(Math.round(diff / size), unit)
  }
  if (abs < 5) return rtf.format(0, 'second')
  return rtf.format(Math.round(diff), 'second')
}

/** Days until a date (negative when past); null when unset. */
export function daysUntil(v: string | number | Date | null | undefined, now: number = Date.now()): number | null {
  const d = parseDate(v)
  if (!d) return null
  return Math.floor((d.getTime() - now) / 86400000)
}

/** "listen_port" → "Listen port". Used as a last-resort label. */
export function humanize(name: string): string {
  const s = name.replace(/[_.-]+/g, ' ').trim()
  return s ? s.charAt(0).toUpperCase() + s.slice(1) : s
}

/** Shortens long ids: "srv_01HZX…9KQ". */
export function shortId(id: string | null | undefined, keep = 6): string {
  if (!id) return '—'
  if (id.length <= keep * 2 + 2) return id
  return `${id.slice(0, keep + 4)}…${id.slice(-keep)}`
}

/** Splits bytes into a value/unit pair for inputs. */
export const BYTE_INPUT_UNITS = [
  { label: 'MB', factor: 1024 ** 2 },
  { label: 'GB', factor: 1024 ** 3 },
  { label: 'TB', factor: 1024 ** 4 },
] as const

/** Units for `*_bps` limit inputs; values are stored in bits per second. */
export const RATE_INPUT_UNITS = [
  { label: 'Kbps', factor: 1_000 },
  { label: 'Mbps', factor: 1_000_000 },
  { label: 'Gbps', factor: 1_000_000_000 },
] as const

/** Picks the largest unit that represents `value` as an integer-ish number. */
export function pickUnit<T extends { factor: number }>(value: number, units: readonly T[]): T {
  let best = units[0]!
  for (const u of units) {
    if (value >= u.factor && Math.abs(value / u.factor - Math.round((value / u.factor) * 100) / 100) < 1e-9) best = u
  }
  return best
}

/** Picks the largest unit whose factor (> 1) divides `value` evenly, falling back to `pickUnit`. */
export function bestScale<T extends { factor: number }>(value: number, units: readonly T[]): T {
  if (value > 0) {
    let exact: T | null = null
    for (const u of units) {
      if (u.factor > 1 && value >= u.factor && value % u.factor === 0) exact = u
    }
    if (exact) return exact
  }
  return pickUnit(value, units)
}
