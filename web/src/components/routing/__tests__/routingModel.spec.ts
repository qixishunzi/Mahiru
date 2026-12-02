import { describe, expect, it } from 'vitest'
import type { RoutingPolicy, RoutingRule } from '@/api/types'
import {
  actionProblem,
  actionTarget,
  cleanAction,
  cleanMatch,
  groupPoliciesByScope,
  invalidMatchValues,
  isMatchEmpty,
  issuesByRule,
  matchChips,
  moveItem,
  parseRoutingPreview,
  rulePayload,
  scopeRank,
  sortPolicies,
  sortRules,
} from '../routingModel'

const base = { created_at: '', updated_at: '', remark: '', version: 1, inherit: true, enabled: true, default_action: { type: 'direct' } }

function policy(id: string, scope: string, priority: number): RoutingPolicy {
  return { ...base, id, name: id, scope, scope_id: null, priority }
}

function rule(id: string, priority: number): RoutingRule {
  return {
    id,
    created_at: '',
    updated_at: '',
    policy_id: 'p',
    name: id,
    group_name: '',
    priority,
    enabled: true,
    match: {},
    action: { type: 'direct' },
    remark: '',
  }
}

describe('ordering', () => {
  it('ranks scopes from specific to general', () => {
    expect(scopeRank('user_subaccount')).toBe(0)
    expect(scopeRank('global')).toBe(7)
    expect(scopeRank('bogus')).toBe(8)
  })
  it('sorts policies by scope, priority and id', () => {
    const sorted = sortPolicies([policy('g', 'global', 0), policy('b', 'server', 5), policy('a', 'server', 5), policy('u', 'user', 9)])
    expect(sorted.map((p) => p.id)).toEqual(['u', 'a', 'b', 'g'])
    const groups = groupPoliciesByScope([policy('g', 'global', 0), policy('b', 'server', 5), policy('a', 'server', 1)])
    expect(groups.map((g) => [g.scope, g.policies.map((p) => p.id)])).toEqual([
      ['server', ['a', 'b']],
      ['global', ['g']],
    ])
  })
  it('sorts rules by priority then id', () => {
    expect(sortRules([rule('b', 2), rule('c', 1), rule('a', 2)]).map((r) => r.id)).toEqual(['c', 'a', 'b'])
  })
  it('moves items immutably', () => {
    const list = ['a', 'b', 'c', 'd']
    expect(moveItem(list, 0, 2)).toEqual(['b', 'c', 'a', 'd'])
    expect(moveItem(list, 3, 0)).toEqual(['d', 'a', 'b', 'c'])
    expect(moveItem(list, 1, 1)).toEqual(list)
    expect(moveItem(list, -1, 2)).toEqual(list)
    expect(moveItem(list, 1, 9)).toEqual(list)
    expect(list).toEqual(['a', 'b', 'c', 'd'])
  })
})

describe('match', () => {
  it('cleans, trims, lowercases and de-duplicates', () => {
    const m = cleanMatch({
      domain: [' Example.com ', 'example.com', ''],
      domain_regex: ['^A.*'],
      ip_cidr: ['10.0.0.0/8'],
      port: [],
      asn: [13335, 13335, Number.NaN, -1],
      ip_version: 5,
      network: 'tcp',
      users: ['usr_1', 'usr_1'],
      protocol: ['TLS'],
    })
    expect(m).toEqual({
      domain: ['example.com'],
      domain_regex: ['^A.*'],
      ip_cidr: ['10.0.0.0/8'],
      protocol: ['tls'],
      users: ['usr_1'],
      asn: [13335],
      network: 'tcp',
    })
    expect(isMatchEmpty({ domain: [' '], network: 'icmp' })).toBe(true)
    expect(isMatchEmpty(null)).toBe(true)
  })
  it('builds chips in a stable order', () => {
    const chips = matchChips({ users: ['usr_1'], network: 'udp', domain_suffix: ['openai.com'], asn: [1], ip_version: 6 })
    expect(chips.map((c) => [c.field, c.values, c.ref])).toEqual([
      ['domain_suffix', ['openai.com'], undefined],
      ['asn', ['AS1'], undefined],
      ['ip_version', ['IPv6'], undefined],
      ['network', ['UDP'], undefined],
      ['users', ['usr_1'], 'users'],
    ])
  })
  it('finds invalid CIDRs, ports and regular expressions', () => {
    const bad = invalidMatchValues({
      ip_cidr: ['10.0.0.0/8', '300.1.1.1', '2001:db8::/32'],
      source_ip: ['1.2.3.4/33'],
      port: ['443', '1000-2000', '70000', '20-10', 'http'],
      domain_regex: ['(unclosed'],
    })
    expect(bad).toEqual([
      { field: 'ip_cidr', value: '300.1.1.1' },
      { field: 'source_ip', value: '1.2.3.4/33' },
      { field: 'port', value: '70000' },
      { field: 'port', value: '20-10' },
      { field: 'port', value: 'http' },
      { field: 'domain_regex', value: '(unclosed' },
    ])
  })
})

describe('action', () => {
  it('keeps only fields of the action type', () => {
    expect(cleanAction({ type: 'outbound', outbound_id: 'out_1', node_id: 'nod_1' })).toEqual({ type: 'outbound', outbound_id: 'out_1' })
    expect(cleanAction({ type: 'failover', members: ['a', 'a', 'b'], strategy: 'failover', chain_id: 'x' })).toEqual({
      type: 'failover',
      members: ['a', 'b'],
      strategy: 'failover',
    })
    expect(cleanAction({ type: 'block', outbound_id: 'x' })).toEqual({ type: 'block' })
    expect(cleanAction(null)).toEqual({ type: 'direct' })
  })
  it('reports missing targets', () => {
    expect(actionProblem({ type: 'direct' })).toBeNull()
    expect(actionProblem({ type: 'outbound' })).toBe('outbound_required')
    expect(actionProblem({ type: 'balance', members: ['a'] })).toBe('members_required')
    expect(actionProblem({ type: 'balance', members: ['a', 'b'] })).toBeNull()
    expect(actionProblem({ type: 'egress_ip', egress_ip: ' ' })).toBe('egress_ip_required')
    expect(actionProblem({ type: 'teleport' })).toBe('unknown_type')
  })
  it('exposes the referenced objects', () => {
    expect(actionTarget({ type: 'chain', chain_id: 'chn_1' })).toEqual({ resource: 'forward-chains', ids: ['chn_1'] })
    expect(actionTarget({ type: 'interface', interface: 'eth1' })).toEqual({ text: 'eth1' })
    expect(actionTarget({ type: 'direct' })).toBeNull()
  })
})

describe('analysis and payload', () => {
  it('groups issues by rule', () => {
    const map = issuesByRule([
      { rule_id: 'r1', kind: 'shadowed', message: 'x', other_rule_id: 'r0' },
      { rule_id: 'r1', kind: 'conflict', message: 'y' },
      { rule_id: '', kind: 'loop', message: 'z' },
    ])
    expect(map.get('r1')).toHaveLength(2)
    expect(map.size).toBe(1)
    expect(issuesByRule(null).size).toBe(0)
  })
  it('builds clean payloads', () => {
    expect(
      rulePayload({
        name: ' AI ',
        enabled: true,
        match: { domain_suffix: ['OpenAI.com'], port: [''] },
        action: { type: 'node', node_id: 'nod_1', outbound_id: 'x' },
      }),
    ).toEqual({
      name: 'AI',
      group_name: '',
      enabled: true,
      match: { domain_suffix: ['openai.com'] },
      action: { type: 'node', node_id: 'nod_1' },
      remark: '',
    })
  })
})

describe('compiled preview', () => {
  it('normalises backend rows with untagged compiled rules', () => {
    const m = parseRoutingPreview({
      rules: [
        {
          index: 0,
          origin: { policy_id: 'rtp_1', rule_id: 'rtr_1', name: 'AI', scope: 'user' },
          rule: { Name: 'AI', Match: { domain_suffix: ['OpenAI.com'] }, Identities: ['u.a.b', 'u.c.d'], OutboundTag: 'out-us', Block: false },
        },
        { index: 1, origin: { name: 'ads', scope: 'global' }, rule: { Name: 'ads', Match: {}, Block: true } },
      ],
      final: 'direct',
      issues: [{ kind: 'invalid', message: 'x', rule_id: 'rtr_9' }],
    })
    expect(m?.rows).toEqual([
      {
        index: 0,
        origin: { name: 'AI', scope: 'user', policy_id: 'rtp_1', rule_id: 'rtr_1' },
        match: { domain_suffix: ['openai.com'] },
        target: 'out-us',
        block: false,
        identities: 2,
      },
      { index: 1, origin: { name: 'ads', scope: 'global', policy_id: undefined, rule_id: undefined }, match: {}, target: 'block', block: true, identities: 0 },
    ])
    expect(m?.final).toBe('direct')
    expect(m?.issues).toHaveLength(1)
  })
  it('rejects unknown payloads', () => {
    expect(parseRoutingPreview(null)).toBeNull()
    expect(parseRoutingPreview({ foo: 1 })).toBeNull()
  })
})
