import { describe, expect, it } from 'vitest'
import type { Locale, MessageTree } from '@/i18n'
import zhCN from '@/i18n/locales/zh-CN'
import en from '@/i18n/locales/en'

const messages: Record<Locale, MessageTree> = { 'zh-CN': zhCN, en }

// Every static t('…') key used by the users / billing area must exist in both locales.
const sources = import.meta.glob<string>(
  [
    '/src/pages/admin/{users,user-groups,plans,subscriptions,sub-templates,traffic,announcements}/**/*.{vue,ts}',
    '/src/components/{users,billing}/**/*.{vue,ts}',
    '!**/__tests__/**',
  ],
  { query: '?raw', import: 'default', eager: true },
)

function has(tree: MessageTree, key: string): boolean {
  let cur: MessageTree | string | undefined = tree
  for (const part of key.split('.')) {
    if (typeof cur !== 'object' || cur === null) return false
    cur = cur[part]
  }
  return typeof cur === 'string'
}

describe('users and billing i18n keys', () => {
  it('resolve in zh-CN and en', () => {
    const keys = new Set<string>()
    for (const src of Object.values(sources)) {
      for (const m of src.matchAll(/\bt\(\s*'([a-zA-Z0-9_.-]+)'/g)) keys.add(m[1]!)
    }
    expect(Object.keys(sources).length).toBeGreaterThan(20)
    expect(keys.size).toBeGreaterThan(50)
    const missing = [...keys].filter((k) => !has(messages['zh-CN'], k) || !has(messages.en, k))
    expect(missing).toEqual([])
  })
})
