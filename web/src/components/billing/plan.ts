// Plan form helpers: keep type, traffic, validity and reset policy consistent
// (docs/TRAFFIC.md, model.Plan).
import type { PlanPermissions, ResetPolicy } from '@/api/types'

export const PLAN_TYPES = ['periodic', 'one_time', 'time', 'unlimited', 'permanent', 'dedicated'] as const
export const RESET_KINDS = ['daily', 'weekly', 'monthly', 'anniversary', 'custom', 'never', 'manual'] as const

export type ValidityMode = 'duration' | 'fixed' | 'permanent'

type Model = Record<string, unknown>

export function defaultReset(): ResetPolicy {
  return { kind: 'monthly', day: 1 }
}

export function defaultPermissions(): PlanPermissions {
  return {
    dedicated_exit: false,
    chain_use: false,
    self_forward_quota: 0,
    self_route_node_quota: 0,
    external_import_quota: 0,
  }
}

export function normalizeReset(v: unknown): ResetPolicy {
  if (!v || typeof v !== 'object') return { kind: 'never' }
  const r = v as Partial<ResetPolicy>
  return { kind: r.kind || 'never', day: r.day, weekday: r.weekday, interval_days: r.interval_days }
}

export function normalizePermissions(v: unknown): PlanPermissions {
  return { ...defaultPermissions(), ...((v && typeof v === 'object' ? v : {}) as Partial<PlanPermissions>) }
}

/** Keeps only the parameters that belong to the reset kind. */
export function cleanReset(r: ResetPolicy): ResetPolicy {
  switch (r.kind) {
    case 'weekly':
      return { kind: r.kind, weekday: clamp(r.weekday ?? 1, 0, 6) }
    case 'monthly':
      return { kind: r.kind, day: clamp(r.day ?? 1, 1, 31) }
    case 'custom':
      return { kind: r.kind, interval_days: Math.max(1, r.interval_days ?? 30) }
    default:
      return { kind: r.kind }
  }
}

function clamp(n: number, lo: number, hi: number): number {
  return Math.min(hi, Math.max(lo, Math.round(n)))
}

export function validityMode(m: Model): ValidityMode {
  if (m.permanent === true) return 'permanent'
  if (typeof m.fixed_expire_at === 'string' && m.fixed_expire_at) return 'fixed'
  return 'duration'
}

/** Writes the validity fields for a mode; only fields present in `fields` are touched. */
export function applyValidity(m: Model, mode: ValidityMode, fields: ReadonlySet<string>): void {
  const set = (k: string, v: unknown) => {
    if (fields.has(k)) m[k] = v
  }
  if (mode === 'permanent') {
    set('permanent', true)
    set('duration_days', 0)
    set('fixed_expire_at', null)
  } else if (mode === 'fixed') {
    set('permanent', false)
    set('duration_days', 0)
    if (!(typeof m.fixed_expire_at === 'string' && m.fixed_expire_at)) {
      set('fixed_expire_at', new Date(Date.now() + 30 * 86400000).toISOString())
    }
  } else {
    set('permanent', false)
    set('fixed_expire_at', null)
    if (!(typeof m.duration_days === 'number' && m.duration_days > 0)) set('duration_days', 30)
  }
}

/**
 * Adjusts dependent fields when the plan type changes so that the saved plan
 * is self-consistent. Only fields present in `fields` are written.
 */
export function applyPlanType(m: Model, type: string, fields: ReadonlySet<string>): void {
  const prev = typeof m.type === 'string' ? m.type : ''
  const set = (k: string, v: unknown) => {
    if (fields.has(k)) m[k] = v
  }
  set('type', type)
  if (type === 'unlimited') set('unlimited', true)
  else if (prev === 'unlimited') set('unlimited', false)
  if (type === 'time' && prev !== 'time' && !m.traffic_bytes) set('unlimited', true)

  if (type === 'permanent') applyValidity(m, 'permanent', fields)
  else if (prev === 'permanent') applyValidity(m, 'duration', fields)

  const reset = normalizeReset(m.reset)
  if (type === 'one_time' || type === 'permanent') set('reset', { kind: 'never' })
  else if (type === 'periodic' && (reset.kind === 'never' || reset.kind === 'manual')) set('reset', defaultReset())
}

/** Whether the traffic quota input is meaningful for the current model. */
export function trafficEditable(m: Model): boolean {
  return m.type !== 'unlimited' && m.unlimited !== true
}

export type Translate = (key: string, params?: Record<string, unknown>) => string

/** Human description of a reset policy, e.g. "Monthly on day 1". */
export function describeReset(r: ResetPolicy | null | undefined, t: Translate): string {
  const p = normalizeReset(r)
  switch (p.kind) {
    case 'daily':
      return t('plan.resetDesc.daily')
    case 'weekly':
      return t('plan.resetDesc.weekly', { day: t(`plan.weekday.${clamp(p.weekday ?? 1, 0, 6)}`) })
    case 'monthly':
      return t('plan.resetDesc.monthly', { day: clamp(p.day ?? 1, 1, 28) })
    case 'anniversary':
      return t('plan.resetDesc.anniversary')
    case 'custom':
      return t('plan.resetDesc.custom', { n: Math.max(1, p.interval_days ?? 1) })
    case 'manual':
      return t('plan.resetDesc.manual')
    case 'never':
      return t('plan.resetDesc.never')
    default:
      return p.kind
  }
}

/** Greatest common divisor for ratio simplification. */
export function gcd(a: number, b: number): number {
  let x = Math.abs(Math.trunc(a))
  let y = Math.abs(Math.trunc(b))
  while (y) [x, y] = [y, x % y]
  return x || 1
}

/** Converts a decimal multiplier (e.g. 1.5) into a reduced integer ratio (3/2). */
export function decimalToRatio(v: number, maxDen = 1000): { num: number; den: number } {
  if (!Number.isFinite(v) || v < 0) return { num: 1, den: 1 }
  if (v === 0) return { num: 0, den: 1 }
  let den = 1
  while (den < maxDen && Math.abs(Math.round(v * den) - v * den) > 1e-9) den *= 10
  const num = Math.round(v * den)
  const g = gcd(num, den)
  return { num: num / g, den: den / g }
}
