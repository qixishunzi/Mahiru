import { describe, expect, it } from 'vitest'
import { normalizeSiteHost, siteCategory } from '../siteCategory'

describe('normalizeSiteHost', () => {
  it('removes URL decoration, ports and trailing dots', () => {
    expect(normalizeSiteHost('HTTPS://WWW.GITHUB.COM:443/api')).toBe('www.github.com')
    expect(normalizeSiteHost('https://user:pass@api.github.com:443/v3')).toBe('api.github.com')
    expect(normalizeSiteHost('[2001:db8::1]:443')).toBe('2001:db8::1')
    expect(normalizeSiteHost('api.openai.com.')).toBe('api.openai.com')
  })

  it('keeps unbracketed IPv6 intact', () => {
    expect(normalizeSiteHost('2001:db8::1')).toBe('2001:db8::1')
  })
})

describe('siteCategory', () => {
  it('recognizes the expanded service groups', () => {
    expect(siteCategory('cdn.oaistatic.com')).toBe('ai')
    expect(siteCategory('sydney.bing.com:443')).toBe('microsoft')
    expect(siteCategory('static.cloudflare.com')).toBe('cdn')
    expect(siteCategory('raw.githubusercontent.com')).toBe('dev')
    expect(siteCategory('steamcontent.com')).toBe('game')
    expect(siteCategory('img.example.cn')).toBe('cn')
  })

  it('does not use substring matches', () => {
    expect(siteCategory('notgithub.com')).toBe('other')
    expect(siteCategory('myopenai.com')).toBe('other')
  })

  it('handles IPv4, IPv6 and URL-like destinations', () => {
    expect(siteCategory('192.0.2.1:443')).toBe('ip')
    expect(siteCategory('https://[2001:db8::1]:443/')).toBe('ip')
    expect(siteCategory('https://api.github.com/v3')).toBe('dev')
  })
})
