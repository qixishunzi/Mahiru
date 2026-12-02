import { describe, expect, it } from 'vitest'
import { fromMatrix, matrixSummary, requiredFor, specialImplied, toMatrix } from '../permMatrix'

const RES = ['servers', 'users', 'roles']
const SPECIAL = ['servers:exec_task', 'users:credentials']

describe('permission matrix', () => {
  it('maps a list to levels, specials and extras', () => {
    const m = toMatrix(['servers:read', 'users:write', 'roles:*', 'users:credentials', 'mcp:write'], RES, SPECIAL)
    expect(m.superuser).toBe(false)
    expect(m.levels).toEqual({ servers: 'read', users: 'write', roles: 'all' })
    expect(m.special).toEqual({ 'servers:exec_task': false, 'users:credentials': true })
    expect(m.extra).toEqual(['mcp:write'])
  })

  it('treats write as the stronger level when both are listed', () => {
    expect(toMatrix(['users:read', 'users:write'], RES, SPECIAL).levels.users).toBe('write')
  })

  it('round-trips a list (write keeps an explicit read)', () => {
    const list = ['servers:read', 'users:read', 'users:write', 'roles:*', 'users:credentials', 'mcp:write']
    const m = toMatrix(list, RES, SPECIAL)
    expect(fromMatrix(m, RES, SPECIAL)).toEqual(list)
  })

  it('normalises write without read', () => {
    const m = toMatrix(['users:write'], RES, SPECIAL)
    expect(fromMatrix(m, RES, SPECIAL)).toEqual(['users:read', 'users:write'])
  })

  it('collapses to * for super users', () => {
    const m = toMatrix(['*', 'servers:read'], RES, SPECIAL)
    expect(m.superuser).toBe(true)
    expect(fromMatrix(m, RES, SPECIAL)).toEqual(['*'])
  })

  it('drops specials implied by x:*', () => {
    const m = toMatrix(['servers:*', 'servers:exec_task'], RES, SPECIAL)
    expect(specialImplied(m, 'servers:exec_task')).toBe(true)
    expect(specialImplied(m, 'users:credentials')).toBe(false)
    expect(fromMatrix(m, RES, SPECIAL)).toEqual(['servers:*'])
  })

  it('handles empty input and ignores blanks', () => {
    const m = toMatrix(null, RES, SPECIAL)
    expect(Object.values(m.levels).every((l) => l === 'none')).toBe(true)
    expect(fromMatrix(toMatrix([' ', ''], RES, SPECIAL), RES, SPECIAL)).toEqual([])
  })

  it('reports the permission needed to grant a level and summarises', () => {
    expect(requiredFor('users', 'read')).toBe('users:read')
    expect(requiredFor('users', 'write')).toBe('users:write')
    expect(requiredFor('users', 'all')).toBe('users:*')
    expect(requiredFor('users', 'none')).toBeNull()
    const s = matrixSummary(toMatrix(['servers:read', 'users:write', 'roles:*', 'users:credentials'], RES, SPECIAL))
    expect(s).toEqual({ read: 1, write: 1, all: 1, special: 1 })
  })
})
