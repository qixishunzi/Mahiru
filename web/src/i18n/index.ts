import { createI18n } from 'vue-i18n'

// Messages are split into one module per area (common.ts, nav.ts, servers.ts…)
// under locales/<locale>/. Every module default-exports an object whose
// top-level keys are namespaces; modules are deep-merged at startup.
// A unit test (i18n.spec.ts) asserts zh-CN and en expose identical keys.

export type Locale = 'zh-CN' | 'en'
export const LOCALES: { value: Locale; label: string }[] = [
  { value: 'zh-CN', label: '简体中文' },
  { value: 'en', label: 'English' },
]

export type MessageTree = { [key: string]: string | MessageTree }

export function deepMerge(target: MessageTree, src: MessageTree): MessageTree {
  for (const [k, v] of Object.entries(src)) {
    const cur = target[k]
    if (typeof v === 'object' && v !== null && typeof cur === 'object' && cur !== null) {
      deepMerge(cur, v)
    } else {
      target[k] = typeof v === 'object' ? deepMerge({}, v) : v
    }
  }
  return target
}

function collect(mods: Record<string, { default: MessageTree }>): MessageTree {
  const out: MessageTree = {}
  for (const key of Object.keys(mods).sort()) deepMerge(out, mods[key]!.default)
  return out
}

export const messages: Record<Locale, MessageTree> = {
  'zh-CN': collect(import.meta.glob<{ default: MessageTree }>('./locales/zh-CN/*.ts', { eager: true })),
  en: collect(import.meta.glob<{ default: MessageTree }>('./locales/en/*.ts', { eager: true })),
}

const STORAGE_KEY = 'mahiru.locale'

export function detectLocale(): Locale {
  try {
    const saved = localStorage.getItem(STORAGE_KEY)
    if (saved === 'zh-CN' || saved === 'en') return saved
  } catch {
    // storage unavailable
  }
  const nav = typeof navigator !== 'undefined' ? navigator.language : 'zh-CN'
  return nav.toLowerCase().startsWith('zh') ? 'zh-CN' : 'en'
}

export function persistLocale(l: Locale): void {
  try {
    localStorage.setItem(STORAGE_KEY, l)
  } catch {
    // storage unavailable
  }
}

export const i18n = createI18n({
  legacy: false,
  locale: detectLocale(),
  fallbackLocale: 'en',
  messages,
  missingWarn: false,
  fallbackWarn: false,
})

export function setLocale(l: Locale): void {
  i18n.global.locale.value = l
  persistLocale(l)
  document.documentElement.lang = l
}

/** Translates `key` when it exists, otherwise returns `fallback`. */
export function tOr(key: string, fallback: string): string {
  const g = i18n.global
  return g.te(key) || g.te(key, 'en') ? g.t(key) : fallback
}
