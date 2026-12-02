import { describe, expect, it } from 'vitest'
import type { SubscriptionToken } from '@/api/types'
import { clientUrl, currentTokenLinks, linksFrom, tokenState, withFormat } from '../subscriptionUrl'
import { announcementState, audienceResource } from '../announcement'
import { templatePatch, templateScopeResource } from '../templateScope'

describe('template editor helpers', () => {
  it('maps scopes to resources', () => {
    expect(templateScopeResource('plan')).toBe('plans')
    expect(templateScopeResource('user')).toBe('users')
    expect(templateScopeResource('global')).toBeNull()
  })
  it('patches only changed, declared fields', () => {
    const original = { name: 'a', rules: ['MATCH,DIRECT'], groups: [], dns: null, override: '' }
    const draft = { ...original, name: 'b', rules: ['MATCH,Proxy'], dns: { enable: true } }
    expect(templatePatch(draft, original, null)).toEqual({ name: 'b', rules: ['MATCH,Proxy'], dns: { enable: true } })
    expect(templatePatch(draft, original, new Set(['name', 'rules']))).toEqual({ name: 'b', rules: ['MATCH,Proxy'] })
    expect(templatePatch(original, original, null)).toEqual({})
  })
})

describe('announcements', () => {
  const now = Date.parse('2026-06-01T00:00:00Z')
  it('derives the display state', () => {
    expect(announcementState({ visible: false, published_at: null, expires_at: null }, now)).toBe('hidden')
    expect(announcementState({ visible: true, published_at: null, expires_at: null }, now)).toBe('live')
    expect(announcementState({ visible: true, published_at: '2026-07-01T00:00:00Z', expires_at: null }, now)).toBe('scheduled')
    expect(announcementState({ visible: true, published_at: null, expires_at: '2026-05-01T00:00:00Z' }, now)).toBe('expired')
  })
  it('maps audiences to resources', () => {
    expect(audienceResource('plan')).toBe('plans')
    expect(audienceResource('group')).toBeNull()
    expect(audienceResource('all')).toBeNull()
  })
})

function tok(p: Partial<SubscriptionToken>): SubscriptionToken {
  return {
    id: p.id ?? 'stk_1',
    created_at: p.created_at ?? '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    subscription_id: 'sub_1',
    short_code: null,
    expires_at: null,
    revoked_at: null,
    last_access_at: null,
    access_count: 0,
    last_ua: '',
    last_ip: '',
    ...p,
  }
}

describe('subscription urls', () => {
  it('sets or replaces the format parameter', () => {
    expect(withFormat('https://p.example/sub/abc', 'mihomo')).toBe('https://p.example/sub/abc?format=mihomo')
    expect(withFormat('https://p.example/sub/abc?plan=e1', 'singbox')).toBe('https://p.example/sub/abc?plan=e1&format=singbox')
    expect(withFormat('https://p.example/sub/abc?format=clash', 'surge')).toBe('https://p.example/sub/abc?format=surge')
    expect(withFormat('/sub/abc', 'uri')).toBe('/sub/abc?format=uri')
    expect(withFormat('/sub/abc', '')).toBe('/sub/abc')
  })

  it('derives token states', () => {
    const now = Date.parse('2026-06-01T00:00:00Z')
    expect(tokenState(tok({}), now)).toBe('active')
    expect(tokenState(tok({ revoked_at: '2026-05-01T00:00:00Z' }), now)).toBe('revoked')
    expect(tokenState(tok({ expires_at: '2026-05-01T00:00:00Z' }), now)).toBe('expired')
    expect(tokenState(tok({ expires_at: '2026-07-01T00:00:00Z' }), now)).toBe('active')
  })

  it('picks the newest active token links', () => {
    expect(currentTokenLinks([tok({})])).toBeNull()
    expect(
      currentTokenLinks([
        tok({ id: 'a', url: 'https://x/sub/a', created_at: '2026-01-01T00:00:00Z' }),
        tok({ id: 'b', url: 'https://x/sub/b', short_url: 'https://x/s/b', created_at: '2026-02-01T00:00:00Z' }),
        tok({ id: 'c', url: 'https://x/sub/c', created_at: '2026-03-01T00:00:00Z', revoked_at: '2026-03-02T00:00:00Z' }),
      ]),
    ).toEqual({ url: 'https://x/sub/b', short_url: 'https://x/s/b', urls: {} })
  })

  it('uses the panel-built urls map (auto / short / per client)', () => {
    const links = currentTokenLinks([
      { ...tok({ id: 'a' }), urls: { auto: 'https://x/sub/T', short: 'https://x/s/k', mihomo: 'https://x/sub/T?format=mihomo' } },
    ])
    expect(links).toEqual({ url: 'https://x/sub/T', short_url: 'https://x/s/k', urls: { mihomo: 'https://x/sub/T?format=mihomo' } })
    expect(clientUrl(links!, 'mihomo')).toBe('https://x/sub/T?format=mihomo')
    expect(clientUrl(links!, 'singbox')).toBe('https://x/sub/T?format=singbox')
    expect(linksFrom({ token: 'T' } as { url?: string })).toBeNull()
    expect(linksFrom({ url: 'https://x/sub/U', short_url: '', urls: null })).toEqual({ url: 'https://x/sub/U', short_url: undefined, urls: {} })
  })
})
