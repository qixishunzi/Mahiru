// Helpers for the proxy group editor of subscription templates.
import type { GroupFilter, ProxyGroupSpec } from '@/api/types'
import { BUILTIN_TARGETS, formatRule, parseRule } from './rules'

export const GROUP_TYPES = ['select', 'url-test', 'fallback', 'load-balance', 'relay'] as const
export const LB_STRATEGIES = ['consistent-hashing', 'round-robin', 'sticky-sessions'] as const
export const NODE_TYPES = [
  'direct',
  'external',
  'relay',
  'port_forward',
  'multi_hop',
  'server_chain',
  'client_chain',
  'route_sub',
  'split',
  'dedicated_exit',
  'load_balance',
  'high_availability',
  'leased_line',
] as const

/**
 * Checks whether a Go RE2 `name_regex` is syntactically valid.
 * Go inline flag groups like `(?i)` or `(?i:...)` are normalised for JS RegExp.
 */
export function isValidFilterRegex(pattern: string | null | undefined): boolean {
  if (!pattern) return true
  try {
    const normalized = pattern.replace(/\(\?[imsU-]+:/g, '(?:').replace(/\(\?[imsU-]+\)/g, '')
    new RegExp(normalized)
    return true
  } catch {
    return false
  }
}
/** Group types that probe proxies and therefore use url / interval. */
export function usesHealthCheck(type: string): boolean {
  return type === 'url-test' || type === 'fallback' || type === 'load-balance'
}

export function emptyGroup(name: string): ProxyGroupSpec {
  return { name, type: 'select', proxies: [], include_all: false, filter: {} }
}

/** Normalises groups loaded from the API (null arrays, missing filter). */
export function normalizeGroups(list: ProxyGroupSpec[] | null | undefined): ProxyGroupSpec[] {
  return (list ?? []).map((g) => ({ ...g, proxies: g.proxies ?? [], filter: { ...(g.filter ?? {}) } }))
}

export function filterIsSet(f: GroupFilter | null | undefined): boolean {
  if (!f) return false
  return (
    !!f.name_regex ||
    !!f.regions?.length ||
    !!f.protocols?.length ||
    !!f.tags?.length ||
    !!f.server_ids?.length ||
    !!f.types?.length ||
    (f.enabled !== undefined && f.enabled !== null) ||
    (f.healthy !== undefined && f.healthy !== null)
  )
}

/** Returns group names forming a reference cycle (empty when acyclic). */
export function findGroupCycle(groups: readonly ProxyGroupSpec[]): string[] {
  const byName = new Map(groups.map((g) => [g.name, g]))
  const state = new Map<string, 1 | 2>()
  const stack: string[] = []
  const visit = (name: string): string[] | null => {
    state.set(name, 1)
    stack.push(name)
    for (const p of byName.get(name)?.proxies ?? []) {
      if (!byName.has(p)) continue
      const s = state.get(p)
      if (s === 1) return [...stack.slice(stack.indexOf(p)), p]
      if (s === undefined) {
        const c = visit(p)
        if (c) return c
      }
    }
    stack.pop()
    state.set(name, 2)
    return null
  }
  for (const g of groups) {
    if (!state.has(g.name)) {
      const c = visit(g.name)
      if (c) return c
    }
  }
  return []
}

export type GroupIssueCode = 'empty_name' | 'duplicate_name' | 'reserved_name' | 'cycle' | 'no_members' | 'invalid_regex'

export interface GroupIssue {
  index: number
  code: GroupIssueCode
  level: 'error' | 'warning'
}

export function validateGroups(groups: readonly ProxyGroupSpec[]): GroupIssue[] {
  const issues: GroupIssue[] = []
  const names = new Map<string, number>()
  groups.forEach((g, i) => {
    const name = g.name.trim()
    if (!name) issues.push({ index: i, code: 'empty_name', level: 'error' })
    else if ((BUILTIN_TARGETS as readonly string[]).includes(name.toUpperCase())) {
      issues.push({ index: i, code: 'reserved_name', level: 'error' })
    } else if (names.has(name)) issues.push({ index: i, code: 'duplicate_name', level: 'error' })
    else names.set(name, i)
    if (!g.include_all && !(g.proxies ?? []).length && !filterIsSet(g.filter)) {
      issues.push({ index: i, code: 'no_members', level: 'warning' })
    }
    if (g.filter?.name_regex && !isValidFilterRegex(g.filter.name_regex)) {
      issues.push({ index: i, code: 'invalid_regex', level: 'error' })
    }
  })
  const cycle = findGroupCycle(groups)
  if (cycle.length) {
    for (const n of new Set(cycle)) {
      const i = groups.findIndex((g) => g.name === n)
      if (i >= 0) issues.push({ index: i, code: 'cycle', level: 'error' })
    }
  }
  return issues
}

/**
 * Renames a group and updates every reference to it (other groups' proxy
 * lists and rule targets). Returns new arrays; inputs are not modified.
 */
export function renameGroup(
  groups: readonly ProxyGroupSpec[],
  rules: readonly string[],
  from: string,
  to: string,
): { groups: ProxyGroupSpec[]; rules: string[] } {
  if (!from || from === to) return { groups: [...groups], rules: [...rules] }
  const nextGroups = groups.map((g) => ({
    ...g,
    name: g.name === from ? to : g.name,
    proxies: (g.proxies ?? []).map((p) => (p === from ? to : p)),
  }))
  const nextRules = rules.map((line) => {
    const p = parseRule(line)
    if (!p.rule || p.rule.target !== from) return line
    return formatRule({ ...p.rule, target: to })
  })
  return { groups: nextGroups, rules: nextRules }
}

/** Removes a group and drops references to it from other groups. */
export function removeGroup(groups: readonly ProxyGroupSpec[], index: number): ProxyGroupSpec[] {
  const name = groups[index]?.name
  return groups
    .filter((_, i) => i !== index)
    .map((g) => ({ ...g, proxies: (g.proxies ?? []).filter((p) => p !== name) }))
}

/** A name not used yet: "Group", "Group 2", … */
export function uniqueGroupName(groups: readonly ProxyGroupSpec[], base: string): string {
  const used = new Set(groups.map((g) => g.name))
  if (!used.has(base)) return base
  for (let i = 2; ; i++) {
    const n = `${base} ${i}`
    if (!used.has(n)) return n
  }
}
