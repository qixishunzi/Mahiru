import { describe, expect, it } from 'vitest'
import { deepMerge, ensureLocale, i18n, type Locale, type MessageTree } from '../index'
import zhCN from '../locales/zh-CN'
import en from '../locales/en'

const messages: Record<Locale, MessageTree> = { 'zh-CN': zhCN, en }

function keys(tree: MessageTree, prefix = ''): string[] {
  const out: string[] = []
  for (const [k, v] of Object.entries(tree)) {
    const path = prefix ? `${prefix}.${k}` : k
    if (typeof v === 'string') out.push(path)
    else out.push(...keys(v, path))
  }
  return out
}

// vue-i18n treats these characters as message syntax; literal use breaks rendering.
const UNSAFE = /[@|$]/

describe('locale messages', () => {
  it('zh-CN and en define exactly the same keys', () => {
    const zh = new Set(keys(messages['zh-CN']))
    const en = new Set(keys(messages.en))
    const missingInEn = [...zh].filter((k) => !en.has(k))
    const missingInZh = [...en].filter((k) => !zh.has(k))
    expect(missingInEn).toEqual([])
    expect(missingInZh).toEqual([])
  })

  it('messages avoid unescaped vue-i18n syntax characters', () => {
    const bad: string[] = []
    for (const loc of ['zh-CN', 'en'] as const) {
      const walk = (tree: MessageTree, prefix: string) => {
        for (const [k, v] of Object.entries(tree)) {
          const path = `${prefix}.${k}`
          if (typeof v === 'string') {
            if (UNSAFE.test(v.replace(/\{'[@|$]'\}/g, ''))) bad.push(`${loc}:${path}`)
          } else walk(v, path)
        }
      }
      walk(messages[loc], '')
    }
    expect(bad).toEqual([])
  })

  it('placeholders match between locales', () => {
    const ph = (s: string) => (s.match(/\{(\w+)\}/g) ?? []).sort().join(',')
    const flat = (tree: MessageTree, prefix = '', out: Record<string, string> = {}) => {
      for (const [k, v] of Object.entries(tree)) {
        const path = prefix ? `${prefix}.${k}` : k
        if (typeof v === 'string') out[path] = v
        else flat(v, path, out)
      }
      return out
    }
    const zh = flat(messages['zh-CN'])
    const en = flat(messages.en)
    const mismatched = Object.keys(zh).filter((k) => k in en && ph(zh[k]!) !== ph(en[k]!))
    expect(mismatched).toEqual([])
  })

  it('deepMerge merges nested trees without aliasing', () => {
    const a: MessageTree = { x: { y: '1' } }
    const src: MessageTree = { x: { z: '2' }, w: { v: '3' } }
    const out = deepMerge(a, src)
    expect(out).toEqual({ x: { y: '1', z: '2' }, w: { v: '3' } })
    ;(out.w as MessageTree).v = 'changed'
    expect((src.w as MessageTree).v).toBe('3')
  })

  it('ensureLocale registers requested locale messages on i18n', async () => {
    await ensureLocale('zh-CN')
    await ensureLocale('en')
    expect(i18n.global.te('app.brand', 'zh-CN')).toBe(true)
    expect(i18n.global.te('app.brand', 'en')).toBe(true)
  })
})
