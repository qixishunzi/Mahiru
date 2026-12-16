import { describe, expect, it, vi } from 'vitest'
import { ApiError, buildQuery, createClient, parseError } from '../client'

interface Call {
  url: string
  init: RequestInit
}

function mockFetch(status: number, body: unknown, headers: Record<string, string> = {}) {
  const calls: Call[] = []
  const impl = vi.fn(async (url: string, init: RequestInit) => {
    calls.push({ url, init })
    const text = body === undefined ? '' : typeof body === 'string' ? body : JSON.stringify(body)
    return new Response(status === 204 ? null : text, { status, headers })
  })
  return { impl: impl as unknown as typeof fetch, calls }
}

function headerOf(call: Call, name: string): string | undefined {
  const h = call.init.headers as Record<string, string>
  return h[name]
}

describe('api client', () => {
  it('sends the CSRF header on unsafe methods only', async () => {
    const { impl, calls } = mockFetch(200, { data: { ok: true } })
    const c = createClient({ baseUrl: '/api/v1/admin', csrfToken: () => 'tok123', fetchImpl: impl })
    await c.get('/servers')
    await c.post('/servers', { name: 'a' })
    await c.patch('/servers/srv_1', { name: 'b' })
    await c.del('/servers/srv_1')
    expect(headerOf(calls[0]!, 'X-CSRF-Token')).toBeUndefined()
    expect(headerOf(calls[1]!, 'X-CSRF-Token')).toBe('tok123')
    expect(headerOf(calls[2]!, 'X-CSRF-Token')).toBe('tok123')
    expect(headerOf(calls[3]!, 'X-CSRF-Token')).toBe('tok123')
    expect(calls[1]!.init.credentials).toBe('same-origin')
    expect(calls[1]!.init.body).toBe(JSON.stringify({ name: 'a' }))
    expect(headerOf(calls[1]!, 'Content-Type')).toBe('application/json')
  })

  it('unwraps data and paginated meta', async () => {
    const { impl, calls } = mockFetch(200, { data: [{ id: 'a' }], meta: { page: 2, page_size: 10, total: 11 } })
    const c = createClient({ baseUrl: '/api/v1/admin', fetchImpl: impl })
    const r = await c.page<{ id: string }>('/admins', { page: 2, page_size: 10, q: '', role_id: undefined })
    expect(r.items).toEqual([{ id: 'a' }])
    expect(r.meta).toEqual({ page: 2, page_size: 10, total: 11 })
    expect(calls[0]!.url).toBe('/api/v1/admin/admins?page=2&page_size=10')
  })

  it('parses validation errors with field details', async () => {
    const { impl } = mockFetch(400, {
      error: { code: 'validation_failed', message: 'port: conflict', details: [{ field: 'port', message: 'conflict' }] },
    })
    const c = createClient({ baseUrl: '/x', fetchImpl: impl })
    const err = await c.post('/inbounds', {}).catch((e: unknown) => e)
    expect(err).toBeInstanceOf(ApiError)
    const e = err as ApiError
    expect(e.status).toBe(400)
    expect(e.code).toBe('validation_failed')
    expect(e.fieldErrors()).toEqual({ port: 'conflict' })
  })

  it('parses in_use references and request ids', async () => {
    const { impl } = mockFetch(
      409,
      { error: { code: 'in_use', message: 'resource is referenced', references: [{ type: 'admins', id: 'adm_1', name: 'root' }] } },
      { 'X-Request-ID': 'req_abc' },
    )
    const c = createClient({ baseUrl: '/x', fetchImpl: impl })
    const e = (await c.del('/roles/rol_1').catch((x: unknown) => x)) as ApiError
    expect(e.code).toBe('in_use')
    expect(e.references).toEqual([{ type: 'admins', id: 'adm_1', name: 'root' }])
    expect(e.requestId).toBe('req_abc')
  })

  it('prefers the request_id from the 500 body', async () => {
    const { impl } = mockFetch(500, { error: { code: 'internal', message: 'internal server error', request_id: 'req_body' } }, { 'X-Request-ID': 'req_hdr' })
    const c = createClient({ baseUrl: '/x', fetchImpl: impl })
    const e = (await c.get('/a').catch((x: unknown) => x)) as ApiError
    expect(e.code).toBe('internal')
    expect(e.requestId).toBe('req_body')
  })

  it('invokes onUnauthorized for 401 except totp_required, totp_invalid and silent requests', async () => {
    const onUnauthorized = vi.fn()
    const r401 = mockFetch(401, { error: { code: 'unauthenticated', message: 'login required' } })
    const c = createClient({ baseUrl: '/x', fetchImpl: r401.impl, onUnauthorized })
    await c.get('/me').catch(() => null)
    expect(onUnauthorized).toHaveBeenCalledTimes(1)
    await c.get('/me', undefined, { silent401: true }).catch(() => null)
    expect(onUnauthorized).toHaveBeenCalledTimes(1)
    const totp = mockFetch(401, { error: { code: 'totp_required', message: 'two-factor code required' } })
    const c2 = createClient({ baseUrl: '/x', fetchImpl: totp.impl, onUnauthorized })
    const e = (await c2.post('/auth/login', {}).catch((x: unknown) => x)) as ApiError
    expect(e.code).toBe('totp_required')
    expect(onUnauthorized).toHaveBeenCalledTimes(1)
    const totpInvalid = mockFetch(401, { error: { code: 'totp_invalid', message: 'invalid two-factor code' } })
    const c3 = createClient({ baseUrl: '/x', fetchImpl: totpInvalid.impl, onUnauthorized })
    const e2 = (await c3.post('/auth/totp/enable', { code: '000000' }).catch((x: unknown) => x)) as ApiError
    expect(e2.code).toBe('totp_invalid')
    expect(onUnauthorized).toHaveBeenCalledTimes(1)
  })

  it('refreshes CSRF token and retries once on 403 csrf_failed', async () => {
    let tok = 'stale'
    const calls: Call[] = []
    const impl = vi.fn(async (url: string, init: RequestInit) => {
      calls.push({ url, init })
      if ((init.headers as Record<string, string>)['X-CSRF-Token'] === 'stale') {
        return new Response(JSON.stringify({ error: { code: 'csrf_failed', message: 'bad csrf' } }), { status: 403 })
      }
      return new Response(JSON.stringify({ data: { ok: true } }), { status: 200 })
    }) as unknown as typeof fetch
    const onCsrfExpired = vi.fn(async () => {
      tok = 'fresh'
      return true
    })
    const c = createClient({ baseUrl: '/x', csrfToken: () => tok, onCsrfExpired, fetchImpl: impl })
    const res = await c.post<{ ok: boolean }>('/items', { name: 'a' })
    expect(res).toEqual({ ok: true })
    expect(onCsrfExpired).toHaveBeenCalledTimes(1)
    expect(calls).toHaveLength(2)
    expect(headerOf(calls[0]!, 'X-CSRF-Token')).toBe('stale')
    expect(headerOf(calls[1]!, 'X-CSRF-Token')).toBe('fresh')
  })

  it('does not loop infinitely when CSRF retry still returns csrf_failed', async () => {
    const r403 = mockFetch(403, { error: { code: 'csrf_failed', message: 'bad csrf' } })
    const onCsrfExpired = vi.fn(async () => true)
    const c = createClient({ baseUrl: '/x', csrfToken: () => 'bad', onCsrfExpired, fetchImpl: r403.impl })
    const err = (await c.post('/items', {}).catch((x: unknown) => x)) as ApiError
    expect(err.code).toBe('csrf_failed')
    expect(onCsrfExpired).toHaveBeenCalledTimes(1)
    expect(r403.calls).toHaveLength(2)
  })

  it('marks missing endpoints as unavailable', async () => {
    const { impl } = mockFetch(404, { error: { code: 'not_found', message: 'endpoint not found' } })
    const c = createClient({ baseUrl: '/x', fetchImpl: impl })
    const e = (await c.get('/dashboard/summary').catch((x: unknown) => x)) as ApiError
    expect(e.unavailable).toBe(true)
    expect(parseError(404, JSON.stringify({ error: { code: 'not_found', message: 'resource not found' } })).unavailable).toBe(false)
    expect(parseError(501, '').unavailable).toBe(true)
  })

  it('handles non-JSON error bodies and network failures', async () => {
    const html = mockFetch(502, '<html>bad gateway</html>')
    const c = createClient({ baseUrl: '/x', fetchImpl: html.impl })
    const e = (await c.get('/a').catch((x: unknown) => x)) as ApiError
    expect(e.code).toBe('http_502')
    expect(e.message).toBe('HTTP 502')
    const failing = vi.fn(async () => {
      throw new TypeError('Failed to fetch')
    }) as unknown as typeof fetch
    const c2 = createClient({ baseUrl: '/x', fetchImpl: failing })
    const e2 = (await c2.get('/a').catch((x: unknown) => x)) as ApiError
    expect(e2.status).toBe(0)
    expect(e2.code).toBe('network_error')
    expect(e2.isNetwork).toBe(true)
  })

  it('returns null for 204 responses', async () => {
    const { impl } = mockFetch(204, undefined)
    const c = createClient({ baseUrl: '/x', fetchImpl: impl })
    expect(await c.del('/a/1')).toBeNull()
  })

  it('builds query strings', () => {
    expect(buildQuery({ a: 1, b: '', c: null, d: undefined, e: true, f: ['x', 'y'], g: [] })).toBe('?a=1&e=true&f=x%2Cy')
    expect(buildQuery({})).toBe('')
  })
})
