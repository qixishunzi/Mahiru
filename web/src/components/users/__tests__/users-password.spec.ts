import { describe, expect, it } from 'vitest'
import { meetsPasswordPolicy } from '@/utils/password'
import { generatePassword } from '../password'

describe('generatePassword', () => {
  it('always satisfies the backend password policy', () => {
    for (let i = 0; i < 200; i++) {
      const pw = generatePassword()
      expect(pw).toHaveLength(16)
      expect(meetsPasswordPolicy(pw)).toBe(true)
      expect(/[a-z]/.test(pw) && /[A-Z]/.test(pw) && /\d/.test(pw) && /[^A-Za-z0-9]/.test(pw)).toBe(true)
    }
  })
  it('enforces a minimum length of 12', () => {
    expect(generatePassword(4)).toHaveLength(12)
  })
  it('is deterministic for a given random source', () => {
    let s = 1
    const rnd = () => {
      s = (s * 16807) % 2147483647
      return s / 2147483647
    }
    const a = generatePassword(16, rnd)
    s = 1
    expect(generatePassword(16, rnd)).toBe(a)
  })
})
