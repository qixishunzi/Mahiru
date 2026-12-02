import { describe, expect, it } from 'vitest'
import { maskAddress } from '../useHideAddresses'

describe('maskAddress', () => {
  it('keeps only the non-identifying part of an address', () => {
    expect(maskAddress('203.0.113.22')).toBe('203.0.*.*')
    expect(maskAddress('2001:db8::1')).toBe('2001:*')
    expect(maskAddress('node.ddns.example.com')).toBe('*.example.com')
    expect(maskAddress('localhost')).toBe('*')
    expect(maskAddress('')).toBe('')
  })
})
