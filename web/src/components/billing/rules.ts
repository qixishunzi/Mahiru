// Subscription template rules are Clash classical lines:
//   TYPE,PAYLOAD,TARGET[,no-resolve]   and   MATCH,TARGET
// (internal/subscription/format). These helpers convert between the text
// lines stored on the template and the structured rows of the rule builder.

export const RULE_TYPES = [
  'DOMAIN',
  'DOMAIN-SUFFIX',
  'DOMAIN-KEYWORD',
  'DOMAIN-REGEX',
  'IP-CIDR',
  'IP-CIDR6',
  'GEOIP',
  'GEOSITE',
  'DST-PORT',
  'SRC-IP-CIDR',
  'NETWORK',
  'RULE-SET',
  'MATCH',
] as const

/** Rule types that accept the `no-resolve` flag (destination IP matching). */
export const NO_RESOLVE_TYPES: ReadonlySet<string> = new Set(['IP-CIDR', 'IP-CIDR6', 'GEOIP', 'RULE-SET'])

/** Targets every client understands besides group names. */
export const BUILTIN_TARGETS = ['DIRECT', 'REJECT'] as const

export interface TemplateRule {
  type: string
  payload: string
  target: string
  noResolve: boolean
}

export type RuleError = 'empty' | 'unknown_type' | 'missing_payload' | 'missing_target' | 'extra_fields' | 'invalid_payload'

export interface ParsedRule {
  rule: TemplateRule | null
  raw: string
  error: RuleError | null
}

const IPV4_CIDR = /^(25[0-5]|2[0-4]\d|1?\d?\d)(\.(25[0-5]|2[0-4]\d|1?\d?\d)){3}\/(3[0-2]|[12]?\d)$/
const PORT = /^(\d{1,5})(-(\d{1,5}))?$/

function validPort(s: string): boolean {
  return s
    .split('/')
    .every((part) => {
      const m = PORT.exec(part)
      if (!m) return false
      const a = Number(m[1])
      const b = m[3] ? Number(m[3]) : a
      return a >= 0 && a <= 65535 && b >= a && b <= 65535
    })
}

/** Checks the payload of a known rule type; unknown types are not checked. */
export function payloadValid(type: string, payload: string): boolean {
  switch (type) {
    case 'IP-CIDR':
    case 'SRC-IP-CIDR':
      return IPV4_CIDR.test(payload) || (payload.includes(':') && payload.includes('/'))
    case 'IP-CIDR6':
      return payload.includes(':') && payload.includes('/')
    case 'DST-PORT':
      return validPort(payload)
    case 'NETWORK':
      return payload.toLowerCase() === 'tcp' || payload.toLowerCase() === 'udp'
    case 'GEOIP':
      return /^[A-Za-z]{2}$|^[A-Za-z0-9_-]+$/.test(payload)
    default:
      return payload.length > 0
  }
}

export function parseRule(line: string): ParsedRule {
  const raw = line.trim()
  if (!raw) return { rule: null, raw, error: 'empty' }
  const parts = raw.split(',').map((s) => s.trim())
  const type = parts[0]!.toUpperCase()
  const known = (RULE_TYPES as readonly string[]).includes(type)
  if (type === 'MATCH') {
    const target = parts[1] ?? ''
    const rule: TemplateRule = { type, payload: '', target, noResolve: false }
    if (!target) return { rule, raw, error: 'missing_target' }
    if (parts.length > 2) return { rule, raw, error: 'extra_fields' }
    return { rule, raw, error: null }
  }
  const payload = parts[1] ?? ''
  const target = parts[2] ?? ''
  const flag = parts[3] ?? ''
  const noResolve = flag.toLowerCase() === 'no-resolve'
  const rule: TemplateRule = { type, payload, target, noResolve }
  if (!known) return { rule, raw, error: 'unknown_type' }
  if (!payload) return { rule, raw, error: 'missing_payload' }
  if (!target) return { rule, raw, error: 'missing_target' }
  if (parts.length > 4 || (flag && (!noResolve || !NO_RESOLVE_TYPES.has(type)))) return { rule, raw, error: 'extra_fields' }
  if (!payloadValid(type, payload)) return { rule, raw, error: 'invalid_payload' }
  return { rule, raw, error: null }
}

export function formatRule(r: TemplateRule): string {
  const type = r.type.trim().toUpperCase()
  if (type === 'MATCH') return `MATCH,${r.target.trim()}`
  const base = `${type},${r.payload.trim()},${r.target.trim()}`
  return r.noResolve && NO_RESOLVE_TYPES.has(type) ? `${base},no-resolve` : base
}

/** Validates one structured row (builder mode). */
export function ruleRowError(r: TemplateRule): RuleError | null {
  return parseRule(formatRule(r)).error
}

export type RuleIssueCode = RuleError | 'unknown_target' | 'match_not_last' | 'no_match' | 'duplicate'

export interface RuleIssue {
  index: number
  level: 'error' | 'warning'
  code: RuleIssueCode
}

/**
 * Validates a rule list: syntax errors, targets that are neither groups nor
 * built-ins, rules after MATCH (never reached), a missing MATCH and duplicates.
 */
export function validateRules(lines: readonly string[], targets: ReadonlySet<string>): RuleIssue[] {
  const issues: RuleIssue[] = []
  const seen = new Map<string, number>()
  let matchAt = -1
  lines.forEach((line, i) => {
    const p = parseRule(line)
    if (p.error) {
      issues.push({ index: i, level: 'error', code: p.error })
      return
    }
    const r = p.rule!
    if (r.type === 'MATCH' && matchAt < 0) matchAt = i
    else if (matchAt >= 0) issues.push({ index: i, level: 'warning', code: 'match_not_last' })
    if (!targets.has(r.target) && !(BUILTIN_TARGETS as readonly string[]).includes(r.target)) {
      issues.push({ index: i, level: 'warning', code: 'unknown_target' })
    }
    const key = formatRule(r).toUpperCase()
    if (seen.has(key)) issues.push({ index: i, level: 'warning', code: 'duplicate' })
    else seen.set(key, i)
  })
  if (lines.length && matchAt < 0) issues.push({ index: -1, level: 'warning', code: 'no_match' })
  return issues
}

/** Text area → lines (blank lines and `#` comments are dropped). */
export function splitRuleText(text: string): string[] {
  return text
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter((l) => l && !l.startsWith('#'))
}

/** Moves an item inside a list (returns a new list). */
export function moveItem<T>(list: readonly T[], from: number, to: number): T[] {
  const out = [...list]
  if (from < 0 || from >= out.length || to < 0 || to >= out.length || from === to) return out
  const [item] = out.splice(from, 1)
  out.splice(to, 0, item as T)
  return out
}
