import { describe, expect, it } from 'vitest'
import { parseUserImport, splitCsvLine } from '../importUsers'

describe('user import parsing', () => {
  it('splits quoted CSV cells', () => {
    expect(splitCsvLine('a, "b,c" ,"d ""e"""')).toEqual(['a', 'b,c', 'd "e"'])
    expect(splitCsvLine('')).toEqual([''])
  })

  it('parses CSV with a header row', () => {
    const r = parseUserImport('username,email,password,plan_id\nalice,a@x.test,Secret-Pass-1,pln_1\n\n,b@x.test,,\nbob,,,')
    expect(r.error).toBeNull()
    expect(r.rows).toEqual([
      { username: 'alice', email: 'a@x.test', password: 'Secret-Pass-1', plan_id: 'pln_1' },
      { username: 'bob' },
    ])
    expect(r.skipped).toEqual([{ at: 4, reason: 'no_username' }])
  })

  it('parses JSON arrays and reports bad rows', () => {
    const r = parseUserImport('[{"username":" carol ","remark":"vip","group_id":"ugr_1","extra":1}, 5, {"email":"x"}]')
    expect(r.rows).toEqual([{ username: 'carol', remark: 'vip' }])
    expect(r.skipped).toEqual([
      { at: 2, reason: 'bad_row' },
      { at: 3, reason: 'no_username' },
    ])
  })

  it('reports structural errors', () => {
    expect(parseUserImport('   ').error).toBe('empty')
    expect(parseUserImport('[oops').error).toBe('invalid_json')
    expect(parseUserImport('{"username":"a"}').error).toBe('no_header')
    expect(parseUserImport('email\nx@y').error).toBe('no_header')
  })
})
