import { createI18n } from 'vue-i18n'

// Messages are split into one module per area (common.ts, nav.ts, servers.ts…)
// under locales/<locale>/ and rolled up per locale in locales/<locale>/index.ts
// so only the active language is fetched at startup.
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

const STORAGE_KEY = 'mahiru.locale'

export function hasSavedLocale(): boolean {
  try {
    const saved = localStorage.getItem(STORAGE_KEY)
    return saved === 'zh-CN' || saved === 'en'
  } catch {
    return false
  }
}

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
  messages: { 'zh-CN': {}, en: {} } as Record<Locale, MessageTree>,
  missingWarn: false,
  fallbackWarn: false,
})

const loadedLocales = new Set<Locale>()
const inflightLocales = new Map<Locale, Promise<void>>()

const localeLoaders: Record<Locale, () => Promise<{ default: MessageTree }>> = {
  'zh-CN': () => import('./locales/zh-CN'),
  en: () => import('./locales/en'),
}

/** Dynamically loads and registers a single locale chunk, caching it once loaded. */
export async function ensureLocale(locale: Locale): Promise<void> {
  if (loadedLocales.has(locale)) return
  let pending = inflightLocales.get(locale)
  if (!pending) {
    pending = localeLoaders[locale]()
      .then((mod) => {
        i18n.global.setLocaleMessage(locale, mod.default)
        loadedLocales.add(locale)
      })
      .finally(() => {
        inflightLocales.delete(locale)
      })
    inflightLocales.set(locale, pending)
  }
  return pending
}

let localeSeq = 0

export async function setLocale(l: Locale): Promise<void> {
  const seq = ++localeSeq
  await ensureLocale(l)
  if (seq !== localeSeq) return
  i18n.global.locale.value = l
  persistLocale(l)
  if (typeof document !== 'undefined') document.documentElement.lang = l
}

/** Applies the panel default locale when the user has not chosen a locale yet. */
export async function applyDefaultLocale(l: string | undefined): Promise<void> {
  if (hasSavedLocale()) return
  if (l !== 'zh-CN' && l !== 'en') return
  if (i18n.global.locale.value === l) return
  const seq = ++localeSeq
  await ensureLocale(l)
  if (seq !== localeSeq || hasSavedLocale()) return
  i18n.global.locale.value = l
  if (typeof document !== 'undefined') document.documentElement.lang = l
}

/** Translates `key` when it exists, otherwise returns `fallback`. */
export function tOr(key: string, fallback: string): string {
  const g = i18n.global
  return g.te(key) || g.te(key, 'en') ? g.t(key) : fallback
}

// Under Vitest, preload both locales so synchronous unit tests (e.g. labels.spec.ts)
// can call i18n.global.t without an extra setup step; dead-code-eliminated in prod builds.
if (import.meta.env.MODE === 'test') {
  await Promise.all([ensureLocale('zh-CN'), ensureLocale('en')])
}
