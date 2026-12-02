import { describe, expect, it } from 'vitest'
import { parseLogfmt } from '../ops'

describe('parseLogfmt', () => {
  it('splits a slog text line', () => {
    const e = parseLogfmt(
      'time=2026-12-01T16:44:18.948+08:00 level=INFO msg=http method=GET path=/api/v1/admin/nodes/:id status=404 ip=127.0.0.1',
    )
    expect(e.time).toBe('2026-12-01T16:44:18.948+08:00')
    expect(e.level).toBe('INFO')
    expect(e.msg).toBe('http')
    expect(e.attrs).toEqual({ method: 'GET', path: '/api/v1/admin/nodes/:id', status: '404', ip: '127.0.0.1' })
  })

  it('reads quoted values with escapes', () => {
    const e = parseLogfmt('time=2026-12-01T16:42:42+08:00 level=WARN msg="panel listening" err="bad \\"x\\""')
    expect(e.msg).toBe('panel listening')
    expect(e.attrs).toEqual({ err: 'bad "x"' })
  })

  it('keeps other text as the message', () => {
    expect(parseLogfmt('plain text')).toEqual({ message: 'plain text' })
  })
})
