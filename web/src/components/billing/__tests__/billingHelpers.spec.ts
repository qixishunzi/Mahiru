import { describe, expect, it } from 'vitest'
import { decimalToRatio, describeReset } from '../plan'
import { isValidFilterRegex, validateGroups } from '../groups'
import { resourceLink } from '@/router/links'

describe('plan helpers', () => {
  it('supports 0x free-traffic ratio multiplier', () => {
    expect(decimalToRatio(0)).toEqual({ num: 0, den: 1 })
    expect(decimalToRatio(1.5)).toEqual({ num: 3, den: 2 })
  })

  it('clamps monthly reset day descriptions above 28 to 28', () => {
    const t = (k: string, p?: Record<string, unknown>) => `${k}:${JSON.stringify(p ?? {})}`
    expect(describeReset({ kind: 'monthly', day: 31 }, t)).toBe('plan.resetDesc.monthly:{"day":28}')
    expect(describeReset({ kind: 'monthly', day: 15 }, t)).toBe('plan.resetDesc.monthly:{"day":15}')
  })
})

describe('group filter regex validation', () => {
  it('accepts Go RE2 inline flags like (?i)', () => {
    expect(isValidFilterRegex('(?i)hk|hong kong')).toBe(true)
    expect(isValidFilterRegex('(?i:jp|tokyo)')).toBe(true)
    expect(isValidFilterRegex('[unclosed')).toBe(false)
    const issues = validateGroups([
      { name: 'HK', type: 'select', proxies: [], include_all: false, filter: { name_regex: '(?i)hk|香港' } },
    ])
    expect(issues.filter((i) => i.code === 'invalid_regex')).toEqual([])
  })
})

describe('resourceLink routing', () => {
  it('routes roles, backups and admin subscriptions to the right admin views', () => {
    expect(resourceLink('roles')).toEqual({ name: 'admins', query: { tab: 'roles' } })
    expect(resourceLink('backups')).toEqual({ name: 'backups', query: {} })
    expect(resourceLink('subscriptions', 'sub_123')).toEqual({
      name: 'resource',
      params: { resource: 'subscriptions' },
      query: { open: 'sub_123' },
    })
  })
})
