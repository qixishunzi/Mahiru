// Pure helpers for the network-configuration pages (unit tested).
import type { ConfigFieldSpec } from '@/api/config'
import { MASKED } from '@/api/system'
import { daysUntil } from '@/utils/format'
import type { Tone } from '@/utils/status'

// ---------------------------------------------------------------------------
// hosts map ⇄ text ("host ip1 ip2" per line, # comments)
// ---------------------------------------------------------------------------

export function hostsToText(hosts: Record<string, string[]> | null | undefined): string {
  if (!hosts) return ''
  return Object.entries(hosts)
    .map(([h, ips]) => [h, ...(ips ?? [])].join(' '))
    .join('\n')
}

export function textToHosts(text: string): { hosts: Record<string, string[]>; badLines: number[] } {
  const hosts: Record<string, string[]> = {}
  const badLines: number[] = []
  text.split(/\r?\n/).forEach((raw, i) => {
    const line = raw.replace(/#.*$/, '').trim()
    if (!line) return
    const [host, ...ips] = line.split(/\s+/)
    if (!host || !ips.length) {
      badLines.push(i + 1)
      return
    }
    const list = hosts[host] ?? []
    for (const ip of ips) if (!list.includes(ip)) list.push(ip)
    hosts[host] = list
  })
  return { hosts, badLines }
}

// ---------------------------------------------------------------------------
// kind specific config maps (DNS provider credentials, channel config)
// ---------------------------------------------------------------------------

/** Initial map for a kind: defaults for plain fields, empty for the rest. */
export function defaultConfig(fields: readonly ConfigFieldSpec[]): Record<string, string> {
  const out: Record<string, string> = {}
  for (const f of fields) out[f.name] = f.default ?? ''
  return out
}

/**
 * Keeps only the keys of the kind. Secret values the user did not retype
 * stay as the masked marker, which the API treats as "unchanged".
 */
export function normalizeConfig(
  fields: readonly ConfigFieldSpec[],
  value: Record<string, string> | null | undefined,
): Record<string, string> {
  const out: Record<string, string> = {}
  for (const f of fields) {
    const v = value?.[f.name]
    out[f.name] = typeof v === 'string' ? v : ''
  }
  return out
}

/** Names of required fields that are empty (secrets count as set when masked). */
export function missingRequired(fields: readonly ConfigFieldSpec[], value: Record<string, string> | null | undefined): string[] {
  return fields.filter((f) => f.required && !(value?.[f.name] ?? '').trim()).map((f) => f.name)
}

export function isMasked(v: string | null | undefined): boolean {
  return v === MASKED
}

/** One-line description of a notification channel from its non-secret config. */
export function channelTarget(kind: string, config: Record<string, string> | null | undefined): string {
  const c = config ?? {}
  switch (kind) {
    case 'telegram':
      return c.chat_id ?? ''
    case 'smtp':
      return c.to ?? ''
    case 'webhook': {
      const u = c.url ?? ''
      try {
        return u ? new URL(u).host : ''
      } catch {
        return u
      }
    }
    case 'bark':
      return c.server ?? ''
    default:
      return ''
  }
}

// ---------------------------------------------------------------------------
// expiry
// ---------------------------------------------------------------------------

export interface Expiry {
  days: number | null
  tone: Tone
}

/** Days left and tone: expired → bad, within `warnDays` → warn, else ok. */
export function expiryOf(at: string | null | undefined, warnDays = 30, now: number = Date.now()): Expiry {
  const days = daysUntil(at, now)
  if (days === null) return { days: null, tone: 'muted' }
  if (days < 0) return { days, tone: 'bad' }
  if (days <= warnDays) return { days, tone: 'warn' }
  return { days, tone: 'ok' }
}

// ---------------------------------------------------------------------------
// PEM
// ---------------------------------------------------------------------------

export function looksLikeCertificate(pem: string): boolean {
  return /-----BEGIN CERTIFICATE-----[\s\S]+-----END CERTIFICATE-----/.test(pem)
}

export function looksLikePrivateKey(pem: string): boolean {
  return /-----BEGIN (?:RSA |EC |ENCRYPTED )?PRIVATE KEY-----[\s\S]+-----END (?:RSA |EC |ENCRYPTED )?PRIVATE KEY-----/.test(pem)
}

/** "HH:MM" 24h time or empty. */
export function isClock(v: string): boolean {
  return v === '' || /^([01]\d|2[0-3]):[0-5]\d$/.test(v)
}
