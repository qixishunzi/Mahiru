// Client import deep links and the static client catalogue used by the user
// center. Deep links only hand the subscription URL to an installed app; the
// page never fetches anything from these hosts.

export type Platform = 'windows' | 'macos' | 'linux' | 'android' | 'ios'

export interface ClientGuide {
  /** Subscription client id (matches /sub?format= ids from the backend registry). */
  format: string
  name: string
  platforms: Platform[]
  /** Official project page (shown as a plain link). */
  homepage?: string
  /** Distributed through the App Store only. */
  appStore?: boolean
}

export const CLIENT_GUIDES: ClientGuide[] = [
  {
    format: 'clash-verge',
    name: 'Clash Verge Rev',
    platforms: ['windows', 'macos', 'linux'],
    homepage: 'https://github.com/clash-verge-rev/clash-verge-rev',
  },
  { format: 'mihomo', name: 'Clash Meta for Android', platforms: ['android'], homepage: 'https://github.com/MetaCubeX/ClashMetaForAndroid' },
  { format: 'singbox', name: 'sing-box', platforms: ['windows', 'macos', 'linux', 'android', 'ios'], homepage: 'https://sing-box.sagernet.org' },
  { format: 'v2rayn', name: 'v2rayN', platforms: ['windows', 'linux', 'macos'], homepage: 'https://github.com/2dust/v2rayN' },
  { format: 'v2rayng', name: 'v2rayNG', platforms: ['android'], homepage: 'https://github.com/2dust/v2rayNG' },
  { format: 'shadowrocket', name: 'Shadowrocket', platforms: ['ios'], appStore: true },
  { format: 'stash', name: 'Stash', platforms: ['ios', 'macos'], homepage: 'https://stash.ws', appStore: true },
  { format: 'surge', name: 'Surge', platforms: ['ios', 'macos'], homepage: 'https://nssurge.com', appStore: true },
  { format: 'loon', name: 'Loon', platforms: ['ios'], appStore: true },
  { format: 'quanx', name: 'Quantumult X', platforms: ['ios'], appStore: true },
]

export const PLATFORMS: Platform[] = ['windows', 'macos', 'linux', 'android', 'ios']

const enc = encodeURIComponent

function base64(s: string): string {
  // UTF-8 safe base64 without Buffer (browser and node).
  const bytes = new TextEncoder().encode(s)
  let bin = ''
  for (const b of bytes) bin += String.fromCharCode(b)
  return btoa(bin)
}

type Builder = (url: string, name: string) => string

const BUILDERS: Record<string, Builder> = {
  mihomo: (u, n) => `clash://install-config?url=${enc(u)}&name=${enc(n)}`,
  'clash-verge': (u, n) => `clash://install-config?url=${enc(u)}&name=${enc(n)}`,
  clash: (u, n) => `clash://install-config?url=${enc(u)}&name=${enc(n)}`,
  stash: (u, n) => `stash://install-config?url=${enc(u)}&name=${enc(n)}`,
  singbox: (u, n) => `sing-box://import-remote-profile?url=${enc(u)}#${enc(n)}`,
  surge: (u) => `surge:///install-config?url=${enc(u)}`,
  loon: (u) => `loon://import?sub=${enc(u)}`,
  quanx: (u, n) => `quantumult-x:///update-configuration?remote-resource=${enc(JSON.stringify({ server_remote: [`${u}, tag=${n}`] }))}`,
  shadowrocket: (u, n) => `shadowrocket://add/sub://${base64(u)}?remark=${enc(n)}`,
  v2rayng: (u, n) => `v2rayng://install-config?url=${enc(u)}&name=${enc(n)}`,
}

/** Deep link that opens `client` with the subscription, or null when the client has no import scheme. */
export function importLink(client: string, url: string, name: string): string | null {
  const b = BUILDERS[client]
  if (!b || !url) return null
  return b(url, name || 'Mahiru')
}

export function hasImportLink(client: string): boolean {
  return client in BUILDERS
}

/** Regional-indicator flag for an ISO 3166-1 alpha-2 code ("" when invalid). */
export function flagEmoji(cc: string | null | undefined): string {
  if (!cc || !/^[A-Za-z]{2}$/.test(cc)) return ''
  const up = cc.toUpperCase()
  return String.fromCodePoint(0x1f1e6 + up.charCodeAt(0) - 65, 0x1f1e6 + up.charCodeAt(1) - 65)
}
