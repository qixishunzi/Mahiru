import { describe, expect, it } from 'vitest'
import type { Locale, MessageTree } from '@/i18n'
import zhCN from '@/i18n/locales/zh-CN'
import en from '@/i18n/locales/en'
import { adminNav } from '@/layouts/nav'
import { NODE_STEPS } from '@/components/network/nodeWizard'

const messages: Record<Locale, MessageTree> = { 'zh-CN': zhCN, en }

// Keys built at runtime (`nav.sections.${key}` …) that the static scan cannot see.
function has(tree: MessageTree, key: string): boolean {
  let cur: MessageTree | string | undefined = tree
  for (const part of key.split('.')) {
    if (typeof cur !== 'object' || cur === null) return false
    cur = cur[part]
  }
  return typeof cur === 'string'
}

const dynamic = [
  ...adminNav.map((s) => `nav.sections.${s.key}`),
  ...adminNav.flatMap((s) => s.tabs.map((x) => `nav.items.${x.key}`)),
  ...NODE_STEPS.map((s) => `nodew.steps.${s}`),
  // quick-node presets of internal/protocol/registry.go (unknown ids fall back to the protocol name)
  ...[
    'vless-reality-vision',
    'vless-reality-xhttp',
    'vless-reality-grpc',
    'vmess-ws',
    'vmess-tcp',
    'trojan',
    'shadowsocks-2022',
    'shadowsocks',
    'hysteria2',
    'socks5',
    'http',
  ].flatMap((id) => [`nodew.preset.${id}.name`, `nodew.preset.${id}.desc`, `nodew.preset.${id}.chip`]),
  ...['synced', 'pending', 'failed'].map((s) => `srv.card.sync.${s}`),
  ...['all', 'online', 'offline', 'other'].map((s) => `srv.filter.${s}`),
  ...[
    'serversOffline',
    'serversError',
    'chainsFailed',
    'quotaOver',
    'quotaEarly',
    'nodesUnhealthy',
    'usersExhausted',
    'usersExpired',
    'expired',
    'expiring',
  ].map((k) => `dash.att.${k}`),
  ...['unlimited', 'ok', 'fast', 'early', 'over'].map((k) => `dash.quotaTone.${k}`),
  ...['panel', 'server', 'dns', 'certificate', 'custom'].map((k) => `reality.source.${k}`),
  ...['vless-reality-vision', 'vless-reality-xhttp', 'vless-reality-grpc', 'vmess-ws', 'vmess-tcp'].map(
    (id) => `nodew.preset.${id}.variant`,
  ),
]

describe('runtime i18n keys', () => {
  it('resolve in zh-CN and en', () => {
    const missing = dynamic.filter((k) => !has(messages['zh-CN'], k) || !has(messages.en, k))
    expect(missing).toEqual([])
  })
})
