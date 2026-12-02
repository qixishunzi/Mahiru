import type { SubscriptionToken } from '@/api/types'
import { parseDate } from '@/utils/format'

/** Formats documented in docs/API.md (used when /capabilities/clients is unavailable). */
export const DOCUMENTED_FORMATS = [
  'mihomo',
  'clash',
  'singbox',
  'surge',
  'stash',
  'loon',
  'quanx',
  'shadowrocket',
  'v2rayn',
  'uri',
  'base64',
] as const

/** Adds (or replaces) the `format` query parameter of a subscription URL. */
export function withFormat(url: string, format: string): string {
  if (!format) return url
  try {
    const u = new URL(url)
    u.searchParams.set('format', format)
    return u.toString()
  } catch {
    const [base, query = ''] = url.split('?', 2) as [string, string?]
    const params = new URLSearchParams(query)
    params.set('format', format)
    return `${base}?${params.toString()}`
  }
}

export type TokenState = 'active' | 'revoked' | 'expired'

export function tokenState(tok: Pick<SubscriptionToken, 'revoked_at' | 'expires_at'>, now: number = Date.now()): TokenState {
  if (parseDate(tok.revoked_at)) return 'revoked'
  const exp = parseDate(tok.expires_at)
  if (exp && exp.getTime() <= now) return 'expired'
  return 'active'
}

export interface SubscriptionLinks {
  /** Auto-detecting URL (no format). */
  url: string
  short_url?: string
  /** Per-client URLs keyed by client id when the panel provides them. */
  urls: Record<string, string>
}

type TokenLike = SubscriptionToken & { urls?: Record<string, string> | null }

/** Links of the newest active token that carries URLs (`urls.auto`, or the API.md `url`). */
export function currentTokenLinks(tokens: readonly TokenLike[]): SubscriptionLinks | null {
  const candidates = tokens
    .filter((t) => tokenState(t) === 'active' && (t.urls?.auto || t.url))
    .sort((a, b) => (parseDate(b.created_at)?.getTime() ?? 0) - (parseDate(a.created_at)?.getTime() ?? 0))
  const top = candidates[0]
  if (!top) return null
  return linksFrom({ url: top.url, short_url: top.short_url, urls: top.urls })
}

/** Normalises a token / rotation response into links. */
export function linksFrom(x: { url?: string; short_url?: string; urls?: Record<string, string> | null }): SubscriptionLinks | null {
  const urls = { ...(x.urls ?? {}) }
  const url = urls.auto || x.url
  if (!url) return null
  const short = urls.short || x.short_url || undefined
  delete urls.auto
  delete urls.short
  return { url, short_url: short, urls }
}

/** URL for one client: the panel-built one when present, otherwise `url?format=<id>`. */
export function clientUrl(links: SubscriptionLinks, clientId: string): string {
  return links.urls[clientId] || withFormat(links.url, clientId)
}
