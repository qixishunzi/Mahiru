import type { ApiErrorBody, FieldError, PageMeta, Paged, Reference } from './types'

/**
 * Error raised for every failed API call. It carries the parsed error envelope
 * (`{"error": {code, message, details, references, request_id}}`) plus the
 * request id from the `X-Request-ID` header when the body has none.
 */
export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly details: FieldError[]
  readonly references: Reference[]
  readonly requestId: string | null

  constructor(init: {
    status: number
    code: string
    message: string
    details?: FieldError[]
    references?: Reference[]
    requestId?: string | null
  }) {
    super(init.message)
    this.name = 'ApiError'
    this.status = init.status
    this.code = init.code
    this.details = init.details ?? []
    this.references = init.references ?? []
    this.requestId = init.requestId ?? null
  }

  /** The endpoint does not exist (yet) on this backend, or is not implemented. */
  get unavailable(): boolean {
    return (
      this.status === 501 ||
      (this.status === 404 && this.code === 'not_found' && /endpoint not found/i.test(this.message)) ||
      (this.status === 404 && this.code === 'http_404')
    )
  }

  get isNetwork(): boolean {
    return this.status === 0
  }

  /** Field errors keyed by field name (first message wins). */
  fieldErrors(): Record<string, string> {
    const out: Record<string, string> = {}
    for (const d of this.details) {
      if (d.field && !(d.field in out)) out[d.field] = d.message
    }
    return out
  }
}

export function isApiError(e: unknown): e is ApiError {
  return e instanceof ApiError
}

type QueryValue = string | number | boolean | null | undefined | readonly (string | number)[]
export type Query = Record<string, QueryValue>

/** Serialises a query object. Empty strings, null and undefined are dropped. */
export function buildQuery(query?: Query): string {
  if (!query) return ''
  const sp = new URLSearchParams()
  for (const [k, v] of Object.entries(query)) {
    if (v === undefined || v === null || v === '') continue
    if (Array.isArray(v)) {
      if (v.length) sp.set(k, v.join(','))
      continue
    }
    sp.set(k, String(v))
  }
  const s = sp.toString()
  return s ? `?${s}` : ''
}

function isSafeMethod(method: string): boolean {
  const m = method.toUpperCase()
  return m === 'GET' || m === 'HEAD' || m === 'OPTIONS'
}

/**
 * Parses a non-2xx response body into an ApiError. Accepts the standard
 * envelope, a bare error object, or arbitrary text (e.g. a proxy 502 page).
 */
export function parseError(status: number, text: string, headerRequestId?: string | null): ApiError {
  let body: unknown = null
  if (text) {
    try {
      body = JSON.parse(text)
    } catch {
      body = null
    }
  }
  const env = (body && typeof body === 'object' && 'error' in body ? (body as { error: unknown }).error : null) as
    | Partial<ApiErrorBody>
    | null
  if (env && typeof env === 'object' && typeof env.code === 'string') {
    return new ApiError({
      status,
      code: env.code,
      message: typeof env.message === 'string' && env.message ? env.message : env.code,
      details: Array.isArray(env.details) ? env.details : [],
      references: Array.isArray(env.references) ? env.references : [],
      requestId: env.request_id || headerRequestId || null,
    })
  }
  return new ApiError({
    status,
    code: `http_${status}`,
    message: text && text.length < 300 && !text.trimStart().startsWith('<') ? text.trim() : `HTTP ${status}`,
    requestId: headerRequestId ?? null,
  })
}

export interface ClientConfig {
  /** Prefix such as `/api/v1/admin`. */
  baseUrl: string
  /** Returns the CSRF token bound to the current session. */
  csrfToken?: () => string | null | undefined
  /** Called for 401 responses unless the request opted out with `silent401`. */
  onUnauthorized?: (err: ApiError) => void
  /** Called once on 403 `csrf_failed`; return `true` after refreshing the token to retry. */
  onCsrfExpired?: () => Promise<boolean>
  fetchImpl?: typeof fetch
}

export interface RequestOptions {
  query?: Query
  body?: unknown
  signal?: AbortSignal
  headers?: Record<string, string>
  /** Do not invoke `onUnauthorized` (used by session probes). */
  silent401?: boolean
}

export interface Envelope<T> {
  data: T
  meta?: PageMeta
}

export interface ApiClient {
  baseUrl: string
  url(path: string, query?: Query): string
  request<T>(method: string, path: string, opts?: RequestOptions): Promise<Envelope<T>>
  get<T>(path: string, query?: Query, opts?: Omit<RequestOptions, 'query'>): Promise<T>
  page<T>(path: string, query?: Query, opts?: Omit<RequestOptions, 'query'>): Promise<Paged<T>>
  post<T>(path: string, body?: unknown, opts?: Omit<RequestOptions, 'body'>): Promise<T>
  put<T>(path: string, body?: unknown, opts?: Omit<RequestOptions, 'body'>): Promise<T>
  patch<T>(path: string, body?: unknown, opts?: Omit<RequestOptions, 'body'>): Promise<T>
  del<T = null>(path: string, opts?: RequestOptions): Promise<T>
  /** Raw fetch with auth headers, used for downloads (CSV, backups). */
  raw(method: string, path: string, opts?: RequestOptions): Promise<Response>
}

export function createClient(cfg: ClientConfig): ApiClient {
  const doFetch = (input: string, init: RequestInit) => (cfg.fetchImpl ?? fetch)(input, init)

  const url = (path: string, query?: Query) => {
    const p = path.startsWith('/') ? path : `/${path}`
    return `${cfg.baseUrl}${p}${buildQuery(query)}`
  }

  function headersFor(method: string, opts?: RequestOptions, hasBody?: boolean): Record<string, string> {
    const h: Record<string, string> = { Accept: 'application/json', ...(opts?.headers ?? {}) }
    if (hasBody) h['Content-Type'] = 'application/json'
    if (!isSafeMethod(method)) {
      const tok = cfg.csrfToken?.()
      if (tok) h['X-CSRF-Token'] = tok
    }
    return h
  }

  async function rawOnce(
    method: string,
    path: string,
    opts: RequestOptions | undefined,
    csrfRetried: boolean,
  ): Promise<Response> {
    const hasBody = opts?.body !== undefined
    // a FormData body (file upload) is sent as multipart, with its own Content-Type
    const form = typeof FormData !== 'undefined' && opts?.body instanceof FormData ? opts.body : null
    let res: Response
    try {
      res = await doFetch(url(path, opts?.query), {
        method,
        credentials: 'same-origin',
        headers: headersFor(method, opts, hasBody && !form),
        body: form ?? (hasBody ? JSON.stringify(opts?.body) : undefined),
        signal: opts?.signal,
      })
    } catch (e) {
      if (e instanceof DOMException && e.name === 'AbortError') throw e
      throw new ApiError({ status: 0, code: 'network_error', message: e instanceof Error ? e.message : String(e) })
    }
    if (!res.ok) {
      const text = await res.text().catch(() => '')
      const err = parseError(res.status, text, res.headers.get('X-Request-ID'))
      if (res.status === 403 && err.code === 'csrf_failed' && !csrfRetried && cfg.onCsrfExpired) {
        const refreshed = await cfg.onCsrfExpired().catch(() => false)
        if (refreshed) return rawOnce(method, path, opts, true)
      }
      if (res.status === 401 && !opts?.silent401 && err.code !== 'totp_required' && err.code !== 'totp_invalid') {
        cfg.onUnauthorized?.(err)
      }
      throw err
    }
    return res
  }

  function raw(method: string, path: string, opts?: RequestOptions): Promise<Response> {
    return rawOnce(method, path, opts, false)
  }

  async function request<T>(method: string, path: string, opts?: RequestOptions): Promise<Envelope<T>> {
    const res = await raw(method, path, opts)
    if (res.status === 204) return { data: null as T }
    const text = await res.text()
    if (!text) return { data: null as T }
    let body: unknown
    try {
      body = JSON.parse(text)
    } catch {
      throw new ApiError({
        status: res.status,
        code: 'invalid_response',
        message: 'invalid JSON response',
        requestId: res.headers.get('X-Request-ID'),
      })
    }
    if (body && typeof body === 'object' && 'data' in body) {
      const env = body as { data: T; meta?: PageMeta }
      return { data: env.data, meta: env.meta }
    }
    return { data: body as T }
  }

  return {
    baseUrl: cfg.baseUrl,
    url,
    request,
    raw,
    get: async <T>(path: string, query?: Query, opts?: Omit<RequestOptions, 'query'>) =>
      (await request<T>('GET', path, { ...opts, query })).data,
    page: async <T>(path: string, query?: Query, opts?: Omit<RequestOptions, 'query'>) => {
      const r = await request<T[] | null>('GET', path, { ...opts, query })
      const items = Array.isArray(r.data) ? r.data : []
      const meta: PageMeta = r.meta ?? {
        page: 1,
        page_size: items.length,
        total: items.length,
      }
      return { items, meta }
    },
    post: async <T>(path: string, body?: unknown, opts?: Omit<RequestOptions, 'body'>) =>
      (await request<T>('POST', path, { ...opts, body: body ?? {} })).data,
    put: async <T>(path: string, body?: unknown, opts?: Omit<RequestOptions, 'body'>) =>
      (await request<T>('PUT', path, { ...opts, body: body ?? {} })).data,
    patch: async <T>(path: string, body?: unknown, opts?: Omit<RequestOptions, 'body'>) =>
      (await request<T>('PATCH', path, { ...opts, body: body ?? {} })).data,
    del: async <T = null>(path: string, opts?: RequestOptions) => (await request<T>('DELETE', path, opts)).data,
  }
}
