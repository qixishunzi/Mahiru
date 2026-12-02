import { describe, expect, it } from 'vitest'
import { hasAll, hasAny, hasPermission } from '../permission'

describe('hasPermission', () => {
  it('grants everything with *', () => {
    expect(hasPermission(['*'], 'servers:write')).toBe(true)
    expect(hasPermission(['*'], 'backups:restore')).toBe(true)
  })
  it('matches exact permissions', () => {
    expect(hasPermission(['servers:read'], 'servers:read')).toBe(true)
    expect(hasPermission(['servers:read'], 'servers:write')).toBe(false)
    expect(hasPermission(['servers:read'], 'users:read')).toBe(false)
  })
  it('write implies read but not other actions', () => {
    expect(hasPermission(['users:write'], 'users:read')).toBe(true)
    expect(hasPermission(['users:write'], 'users:credentials')).toBe(false)
  })
  it('supports resource wildcards', () => {
    expect(hasPermission(['users:*'], 'users:credentials')).toBe(true)
    expect(hasPermission(['users:*'], 'plans:read')).toBe(false)
  })
  it('handles empty input', () => {
    expect(hasPermission(null, 'a:read')).toBe(false)
    expect(hasPermission([], 'a:read')).toBe(false)
    expect(hasPermission(['a:read'], '')).toBe(false)
  })
  it('hasAll / hasAny', () => {
    expect(hasAll(['a:write', 'b:read'], ['a:read', 'b:read'])).toBe(true)
    expect(hasAll(['a:write'], ['a:read', 'b:read'])).toBe(false)
    expect(hasAny(['a:write'], ['b:read', 'a:read'])).toBe(true)
    expect(hasAny(['a:write'], [])).toBe(true)
  })
})
