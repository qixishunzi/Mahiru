import { describe, expect, it } from 'vitest'
import type { ProxyGroupSpec } from '@/api/types'
import { formatRule, moveItem, parseRule, splitRuleText, validateRules } from '../rules'
import { emptyGroup, findGroupCycle, removeGroup, renameGroup, uniqueGroupName, validateGroups } from '../groups'
import {
  applyPlanType,
  applyValidity,
  cleanReset,
  decimalToRatio,
  describeReset,
  normalizePermissions,
  trafficEditable,
  validityMode,
} from '../plan'
import { rangeToWindow, summarizeSeries } from '../traffic'

describe('rule parsing', () => {
  it('parses classical rules and MATCH', () => {
    expect(parseRule('DOMAIN-SUFFIX,openai.com,AI')).toEqual({
      rule: { type: 'DOMAIN-SUFFIX', payload: 'openai.com', target: 'AI', noResolve: false },
      raw: 'DOMAIN-SUFFIX,openai.com,AI',
      error: null,
    })
    expect(parseRule(' ip-cidr, 10.0.0.0/8 , DIRECT , no-resolve ').rule).toEqual({
      type: 'IP-CIDR',
      payload: '10.0.0.0/8',
      target: 'DIRECT',
      noResolve: true,
    })
    expect(parseRule('MATCH,Proxy').rule).toEqual({ type: 'MATCH', payload: '', target: 'Proxy', noResolve: false })
  })

  it('reports errors', () => {
    expect(parseRule('').error).toBe('empty')
    expect(parseRule('FOO,x,DIRECT').error).toBe('unknown_type')
    expect(parseRule('DOMAIN,,DIRECT').error).toBe('missing_payload')
    expect(parseRule('DOMAIN,a.com').error).toBe('missing_target')
    expect(parseRule('MATCH').error).toBe('missing_target')
    expect(parseRule('DOMAIN,a.com,DIRECT,no-resolve').error).toBe('extra_fields')
    expect(parseRule('IP-CIDR,10.0.0.0/33,DIRECT').error).toBe('invalid_payload')
    expect(parseRule('DST-PORT,70000,DIRECT').error).toBe('invalid_payload')
    expect(parseRule('DST-PORT,1000-2000,DIRECT').error).toBeNull()
    expect(parseRule('NETWORK,udp,REJECT').error).toBeNull()
  })

  it('formats rules and round-trips', () => {
    const lines = ['DOMAIN-SUFFIX,openai.com,AI', 'GEOIP,CN,DIRECT,no-resolve', 'MATCH,Proxy']
    expect(lines.map((l) => formatRule(parseRule(l).rule!))).toEqual(lines)
    // no-resolve is dropped for types that do not support it
    expect(formatRule({ type: 'domain', payload: 'a.com', target: 'X', noResolve: true })).toBe('DOMAIN,a.com,X')
  })

  it('validates rule lists', () => {
    const targets = new Set(['Proxy', 'AI'])
    const issues = validateRules(
      ['MATCH,Proxy', 'DOMAIN,a.com,Nowhere', 'DOMAIN,b.com,AI', 'DOMAIN,b.com,AI', 'bad'],
      targets,
    )
    const codes = issues.map((i) => `${i.index}:${i.code}`)
    expect(codes).toContain('1:match_not_last')
    expect(codes).toContain('1:unknown_target')
    expect(codes).toContain('3:duplicate')
    expect(codes).toContain('4:unknown_type')
    expect(validateRules(['DOMAIN,a.com,DIRECT'], targets).map((i) => i.code)).toEqual(['no_match'])
    expect(validateRules([], targets)).toEqual([])
  })

  it('splits rule text and moves items', () => {
    expect(splitRuleText('# comment\nDOMAIN,a.com,DIRECT\r\n\n MATCH,Proxy ')).toEqual(['DOMAIN,a.com,DIRECT', 'MATCH,Proxy'])
    expect(moveItem(['a', 'b', 'c'], 0, 2)).toEqual(['b', 'c', 'a'])
    expect(moveItem(['a', 'b'], 0, 5)).toEqual(['a', 'b'])
  })
})

describe('proxy groups', () => {
  const g = (name: string, proxies: string[] = []): ProxyGroupSpec => ({ ...emptyGroup(name), proxies })

  it('detects reference cycles', () => {
    expect(findGroupCycle([g('A', ['B']), g('B', ['C']), g('C', ['DIRECT'])])).toEqual([])
    expect(findGroupCycle([g('A', ['B']), g('B', ['A'])])).toEqual(['A', 'B', 'A'])
  })

  it('validates names, members and regexes', () => {
    const bad = [g(''), g('DIRECT', ['x']), g('A', ['x']), g('A', ['y']), { ...g('R', ['x']), filter: { name_regex: '(' } }]
    const codes = validateGroups(bad).map((i) => `${i.index}:${i.code}`)
    expect(codes).toEqual(expect.arrayContaining(['0:empty_name', '0:no_members', '1:reserved_name', '3:duplicate_name', '4:invalid_regex']))
    const ok = [{ ...g('Auto'), include_all: true }, { ...g('HK'), filter: { regions: ['HK'] } }]
    expect(validateGroups(ok)).toEqual([])
  })

  it('renames groups everywhere and removes references', () => {
    const groups = [g('Proxy', ['Auto', 'DIRECT']), g('Auto', ['n1'])]
    const r = renameGroup(groups, ['MATCH,Auto', 'DOMAIN,a.com,Proxy'], 'Auto', 'Fast')
    expect(r.groups.map((x) => x.name)).toEqual(['Proxy', 'Fast'])
    expect(r.groups[0]!.proxies).toEqual(['Fast', 'DIRECT'])
    expect(r.rules).toEqual(['MATCH,Fast', 'DOMAIN,a.com,Proxy'])
    expect(groups[1]!.name).toBe('Auto')
    expect(removeGroup(groups, 1)).toEqual([g('Proxy', ['DIRECT'])])
    expect(uniqueGroupName(groups, 'Auto')).toBe('Auto 2')
    expect(uniqueGroupName(groups, 'New')).toBe('New')
  })
})

describe('plan helpers', () => {
  const all = new Set(['type', 'unlimited', 'traffic_bytes', 'permanent', 'duration_days', 'fixed_expire_at', 'reset'])

  it('keeps type dependent fields consistent', () => {
    const m: Record<string, unknown> = { type: 'periodic', unlimited: false, traffic_bytes: 100, reset: { kind: 'monthly', day: 1 }, duration_days: 30 }
    applyPlanType(m, 'unlimited', all)
    expect(m.unlimited).toBe(true)
    expect(trafficEditable(m)).toBe(false)
    applyPlanType(m, 'one_time', all)
    expect(m.unlimited).toBe(false)
    expect(m.reset).toEqual({ kind: 'never' })
    applyPlanType(m, 'periodic', all)
    expect(m.reset).toEqual({ kind: 'monthly', day: 1 })
    applyPlanType(m, 'permanent', all)
    expect(m.permanent).toBe(true)
    expect(m.duration_days).toBe(0)
    expect(validityMode(m)).toBe('permanent')
    applyPlanType(m, 'periodic', all)
    expect(m.permanent).toBe(false)
    expect(m.duration_days).toBe(30)
  })

  it('only writes fields the resource declares', () => {
    const m: Record<string, unknown> = { type: 'periodic' }
    applyPlanType(m, 'unlimited', new Set(['type']))
    expect(m).toEqual({ type: 'unlimited' })
  })

  it('switches validity modes', () => {
    const m: Record<string, unknown> = { duration_days: 0, fixed_expire_at: null, permanent: false }
    applyValidity(m, 'fixed', all)
    expect(validityMode(m)).toBe('fixed')
    expect(typeof m.fixed_expire_at).toBe('string')
    applyValidity(m, 'duration', all)
    expect(m.fixed_expire_at).toBeNull()
    expect(m.duration_days).toBe(30)
  })

  it('cleans and describes reset policies', () => {
    expect(cleanReset({ kind: 'monthly', day: 40, weekday: 3 })).toEqual({ kind: 'monthly', day: 31 })
    expect(cleanReset({ kind: 'custom' })).toEqual({ kind: 'custom', interval_days: 30 })
    const t = (k: string, p?: Record<string, unknown>) => (p ? `${k}(${JSON.stringify(p)})` : k)
    expect(describeReset({ kind: 'monthly', day: 5 }, t)).toBe('plan.resetDesc.monthly({"day":5})')
    expect(describeReset({ kind: 'weekly', weekday: 2 }, t)).toBe('plan.resetDesc.weekly({"day":"plan.weekday.2"})')
    expect(describeReset(null, t)).toBe('plan.resetDesc.never')
  })

  it('normalizes permissions and converts ratios', () => {
    expect(normalizePermissions(null).self_forward_quota).toBe(0)
    expect(normalizePermissions({ chain_use: true }).chain_use).toBe(true)
    expect(decimalToRatio(1.5)).toEqual({ num: 3, den: 2 })
    expect(decimalToRatio(0.25)).toEqual({ num: 1, den: 4 })
    expect(decimalToRatio(2)).toEqual({ num: 2, den: 1 })
    expect(decimalToRatio(-1)).toEqual({ num: 1, den: 1 })
  })
})

describe('traffic helpers', () => {
  it('converts ranges into windows', () => {
    const now = Date.parse('2026-11-30T12:00:30Z')
    const w = rangeToWindow('24h', now)
    expect(w).toEqual({ from: '2026-11-29T12:01:00.000Z', to: '2026-11-30T12:01:00.000Z', bucket: 'hour' })
    expect(rangeToWindow('30d', now).bucket).toBe('day')
    expect(rangeToWindow('bogus', now).bucket).toBe('hour')
  })

  it('summarizes series', () => {
    const s = summarizeSeries([
      { ts: 'a', up: 1, down: 2, billed: 3 },
      { ts: 'b', up: 10, down: 20, billed: 30 },
    ])
    expect(s).toEqual({ up: 11, down: 22, billed: 33, peak: { ts: 'b', total: 30 } })
    expect(summarizeSeries(null)).toEqual({ up: 0, down: 0, billed: 0, peak: null })
  })
})
