import { describe, expect, it } from 'vitest'
import { CHANNEL_FIELDS, DNS_PROVIDER_FIELDS, summarizeResult } from '@/api/config'
import { secretForSave } from '@/api/system'
import {
  channelTarget,
  defaultConfig,
  expiryOf,
  hostsToText,
  isClock,
  looksLikeCertificate,
  looksLikePrivateKey,
  missingRequired,
  normalizeConfig,
  textToHosts,
} from '../configHelpers'

describe('hosts text', () => {
  it('round-trips a hosts map', () => {
    const hosts = { 'a.example.com': ['1.1.1.1', '2.2.2.2'], 'b.example.com': ['::1'] }
    const text = hostsToText(hosts)
    expect(text).toBe('a.example.com 1.1.1.1 2.2.2.2\nb.example.com ::1')
    expect(textToHosts(text)).toEqual({ hosts, badLines: [] })
  })
  it('merges duplicate hosts, skips comments and reports bad lines', () => {
    const r = textToHosts('# comment\nx.test 1.1.1.1\n\nx.test 1.1.1.1 3.3.3.3 # tail\nlonely\n')
    expect(r.hosts).toEqual({ 'x.test': ['1.1.1.1', '3.3.3.3'] })
    expect(r.badLines).toEqual([5])
  })
  it('handles empty values', () => {
    expect(hostsToText(null)).toBe('')
    expect(textToHosts('')).toEqual({ hosts: {}, badLines: [] })
  })
})

describe('config maps', () => {
  it('builds defaults and keeps only known keys', () => {
    expect(defaultConfig(CHANNEL_FIELDS.bark!)).toEqual({
      server: 'https://api.day.app',
      device_key: '',
      group: 'Mahiru',
      sound: '',
      level: 'auto',
      allow_private: 'false',
    })
    expect(normalizeConfig(DNS_PROVIDER_FIELDS.cloudflare!, { api_token: '******', stray: 'x' })).toEqual({ api_token: '******' })
  })
  it('detects missing required values but accepts masked secrets', () => {
    expect(missingRequired(DNS_PROVIDER_FIELDS.aliyun!, { access_key_id: '', access_key_secret: '******' })).toEqual(['access_key_id'])
    expect(missingRequired(CHANNEL_FIELDS.inapp!, {})).toEqual([])
  })
  it('keeps stored secrets unless retyped', () => {
    expect(secretForSave('', '******')).toBe('******')
    expect(secretForSave('', '')).toBe('')
    expect(secretForSave('new', '******')).toBe('new')
    expect(secretForSave('******', null)).toBe('')
  })
  it('summarises channel targets without secrets', () => {
    expect(channelTarget('webhook', { url: 'https://hooks.example.com/x?y=1', secret: 's' })).toBe('hooks.example.com')
    expect(channelTarget('telegram', { chat_id: '-100123', bot_token: '******' })).toBe('-100123')
    expect(channelTarget('discord', { webhook_url: '******' })).toBe('')
  })
})

describe('misc', () => {
  it('computes expiry tones', () => {
    const now = Date.parse('2026-11-30T00:00:00Z')
    expect(expiryOf('2026-12-05T00:00:00Z', 30, now)).toEqual({ days: 5, tone: 'warn' })
    expect(expiryOf('2027-06-01T00:00:00Z', 30, now).tone).toBe('ok')
    expect(expiryOf('2026-11-01T00:00:00Z', 30, now).tone).toBe('bad')
    expect(expiryOf(null, 30, now)).toEqual({ days: null, tone: 'muted' })
  })
  it('recognises PEM blocks and clock values', () => {
    expect(looksLikeCertificate('-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----')).toBe(true)
    expect(looksLikeCertificate('nope')).toBe(false)
    expect(looksLikePrivateKey('-----BEGIN EC PRIVATE KEY-----\nMHc\n-----END EC PRIVATE KEY-----')).toBe(true)
    expect(looksLikePrivateKey('-----BEGIN PUBLIC KEY-----\nx\n-----END PUBLIC KEY-----')).toBe(false)
    expect(isClock('23:05')).toBe(true)
    expect(isClock('24:00')).toBe(false)
    expect(isClock('')).toBe(true)
  })
  it('summarises action results', () => {
    expect(summarizeResult({ message: 'ok', created: 2, updated: 1 })).toBe('ok · created: 2 · updated: 1')
    expect(summarizeResult(null)).toBe('')
  })
})
