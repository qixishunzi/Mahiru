// Small display helpers shared by the network pages.
import { formatRatio } from '@/utils/format'

/** ISO 3166 alpha-2 code → flag emoji (regional indicators); '' when invalid. */
export function countryFlag(cc: string | null | undefined): string {
  const c = (cc ?? '').trim().toUpperCase()
  if (!/^[A-Z]{2}$/.test(c)) return ''
  return String.fromCodePoint(0x1f1e6 + c.charCodeAt(0) - 65, 0x1f1e6 + c.charCodeAt(1) - 65)
}

/** "host:port" with IPv6 hosts bracketed; '' when no host. */
export function hostPort(host: string | null | undefined, port: number | null | undefined): string {
  const h = (host ?? '').trim()
  if (!h) return port ? `:${port}` : ''
  const hh = h.includes(':') && !h.startsWith('[') ? `[${h}]` : h
  return port ? `${hh}:${port}` : hh
}

/** "↑1.5× ↓1×", or a single value when both directions are equal. */
export function ratioPair(upNum?: number, upDen?: number, downNum?: number, downDen?: number): string {
  const up = formatRatio(upNum ?? 1, upDen ?? 1)
  const down = formatRatio(downNum ?? 1, downDen ?? 1)
  return up === down ? up : `↑${up} ↓${down}`
}

/** Fraction used / quota in percent (0–100); null without a quota. */
export function usagePercent(used: number | null | undefined, quota: number | null | undefined): number | null {
  if (!quota || quota <= 0) return null
  return Math.min(100, Math.max(0, ((used ?? 0) / quota) * 100))
}

const PROTOCOL_NAMES: Record<string, string> = {
  vless: 'VLESS',
  vmess: 'VMess',
  trojan: 'Trojan',
  shadowsocks: 'SS',
  shadowsocks2022: 'SS2022',
  hysteria2: 'Hysteria 2',
  socks: 'SOCKS5',
  http: 'HTTP',
}
const SECURITY_NAMES: Record<string, string> = { tls: 'TLS', reality: 'REALITY' }
const TRANSPORT_NAMES: Record<string, string> = { ws: 'WS', grpc: 'gRPC', xhttp: 'XHTTP', httpupgrade: 'HTTPUpgrade' }

/** Short protocol name for lists and chips, e.g. "VLESS", "SS", "Hysteria 2". */
export function protocolName(p: string | null | undefined): string {
  return p ? (PROTOCOL_NAMES[p] ?? p.toUpperCase()) : ''
}

/** The API filters by protocol ID, while the table shows labels such as SOCKS5. */
export function protocolFilterValue(input: string): string {
  const key = input.trim().toLowerCase()
  return Object.keys(PROTOCOL_NAMES).find((id) => protocolName(id).toLowerCase() === key) ?? key
}

/** What a node runs on besides its protocol, e.g. "REALITY", "WS · TLS" ("" for plain TCP). Hysteria 2 always uses TLS, so it is not repeated. */
export function protocolDetail(p: string | null | undefined, transport: string | null | undefined, security: string | null | undefined): string {
  const parts = [TRANSPORT_NAMES[transport ?? ''] ?? '', p === 'hysteria2' ? '' : (SECURITY_NAMES[security ?? ''] ?? '')]
  return parts.filter(Boolean).join(' · ')
}
