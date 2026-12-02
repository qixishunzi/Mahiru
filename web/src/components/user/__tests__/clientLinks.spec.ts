import { describe, expect, it } from 'vitest'
import { CLIENT_GUIDES, flagEmoji, hasImportLink, importLink } from '../clientLinks'

const URL_ = 'https://panel.example.com/sub/abc?format=mihomo'

describe('importLink', () => {
  it('encodes the subscription URL for clash-like clients', () => {
    expect(importLink('mihomo', URL_, 'My Sub')).toBe(
      'clash://install-config?url=https%3A%2F%2Fpanel.example.com%2Fsub%2Fabc%3Fformat%3Dmihomo&name=My%20Sub',
    )
  })
  it('builds sing-box remote profile links', () => {
    expect(importLink('singbox', 'https://a/b', 'x')).toBe('sing-box://import-remote-profile?url=https%3A%2F%2Fa%2Fb#x')
  })
  it('base64-encodes the URL for Shadowrocket', () => {
    expect(importLink('shadowrocket', 'https://a/b', 'n')).toBe(`shadowrocket://add/sub://${btoa('https://a/b')}?remark=n`)
  })
  it('wraps the URL as a remote resource for Quantumult X', () => {
    const link = importLink('quanx', 'https://a/b', 'tag')!
    expect(link.startsWith('quantumult-x:///update-configuration?remote-resource=')).toBe(true)
    const json = decodeURIComponent(link.split('remote-resource=')[1]!)
    expect(JSON.parse(json)).toEqual({ server_remote: ['https://a/b, tag=tag'] })
  })
  it('returns null for clients without a scheme or without a URL', () => {
    expect(importLink('v2rayn', URL_, 'x')).toBeNull()
    expect(importLink('uri', URL_, 'x')).toBeNull()
    expect(importLink('mihomo', '', 'x')).toBeNull()
    expect(hasImportLink('surge')).toBe(true)
    expect(hasImportLink('base64')).toBe(false)
  })
  it('defaults the profile name', () => {
    expect(importLink('stash', 'u', '')).toBe('stash://install-config?url=u&name=Mahiru')
  })
})

describe('catalogue and flags', () => {
  it('lists every guide with at least one platform', () => {
    for (const g of CLIENT_GUIDES) expect(g.platforms.length).toBeGreaterThan(0)
  })
  it('renders regional indicator flags', () => {
    expect(flagEmoji('jp')).toBe('\u{1F1EF}\u{1F1F5}')
    expect(flagEmoji('')).toBe('')
    expect(flagEmoji('USA')).toBe('')
    expect(flagEmoji(null)).toBe('')
  })
})
