import { describe, expect, it } from 'vitest'
import { joinConnect, splitConnect } from './nodeWizard'

describe('connect address', () => {
  it('splits host and port', () => {
    expect(splitConnect('8.138.224.207:12001')).toEqual({ host: '8.138.224.207', port: 12001 })
    expect(splitConnect(' relay.example.com:443 ')).toEqual({ host: 'relay.example.com', port: 443 })
    expect(splitConnect('relay.example.com')).toEqual({ host: 'relay.example.com', port: 0 })
    expect(splitConnect(':12001')).toEqual({ host: '', port: 12001 })
    expect(splitConnect('')).toEqual({ host: '', port: 0 })
  })
  it('keeps IPv6 addresses whole', () => {
    expect(splitConnect('2001:db8::1')).toEqual({ host: '2001:db8::1', port: 0 })
    expect(splitConnect('[2001:db8::1]:8443')).toEqual({ host: '2001:db8::1', port: 8443 })
    expect(splitConnect('[2001:db8::1]')).toEqual({ host: '2001:db8::1', port: 0 })
  })
  it('rejects bad ports', () => {
    for (const s of ['1.2.3.4:', '1.2.3.4:0', '1.2.3.4:65536', '1.2.3.4:abc', '[2001:db8::1]:x']) expect(splitConnect(s)).toBeNull()
  })
  it('joins back to what was typed', () => {
    expect(joinConnect('8.138.224.207', 12001)).toBe('8.138.224.207:12001')
    expect(joinConnect('relay.example.com', 0)).toBe('relay.example.com')
    expect(joinConnect('2001:db8::1', 8443)).toBe('[2001:db8::1]:8443')
    expect(joinConnect('', 12001)).toBe(':12001')
    for (const s of ['8.138.224.207:12001', '[2001:db8::1]:8443', 'a.example', ':443']) {
      const c = splitConnect(s)!
      expect(joinConnect(c.host, c.port)).toBe(s)
    }
  })
})
