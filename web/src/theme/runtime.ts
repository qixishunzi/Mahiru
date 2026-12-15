import type { GlobalTheme, NDateLocale, NLocale } from 'naive-ui'
import type { Locale } from '@/i18n'

export type NaiveLocalePair = { locale: NLocale; dateLocale: NDateLocale }

let darkThemeCache: GlobalTheme | null = null
let darkThemeInflight: Promise<GlobalTheme> | null = null

const localeCache = new Map<Locale, NaiveLocalePair>()
const localeInflight = new Map<Locale, Promise<NaiveLocalePair>>()

export function peekDarkTheme(): GlobalTheme | null {
  return darkThemeCache
}

export async function ensureDarkTheme(): Promise<GlobalTheme> {
  if (darkThemeCache) return darkThemeCache
  if (!darkThemeInflight) {
    darkThemeInflight = import('naive-ui/es/themes/dark')
      .then((m) => {
        darkThemeCache = m.darkTheme
        return m.darkTheme
      })
      .finally(() => {
        darkThemeInflight = null
      })
  }
  return darkThemeInflight
}

export function peekNaiveLocale(locale: Locale): NaiveLocalePair | null {
  return localeCache.get(locale) ?? null
}

export async function ensureNaiveLocale(locale: Locale): Promise<NaiveLocalePair> {
  const cached = localeCache.get(locale)
  if (cached) return cached
  let pending = localeInflight.get(locale)
  if (!pending) {
    pending = (
      locale === 'zh-CN'
        ? Promise.all([import('naive-ui/es/locales/common/zhCN'), import('naive-ui/es/locales/date/zhCN')])
        : Promise.all([import('naive-ui/es/locales/common/enUS'), import('naive-ui/es/locales/date/enUS')])
    )
      .then(([commonMod, dateMod]) => {
        const pair: NaiveLocalePair = { locale: commonMod.default, dateLocale: dateMod.default }
        localeCache.set(locale, pair)
        return pair
      })
      .finally(() => {
        localeInflight.delete(locale)
      })
    localeInflight.set(locale, pending)
  }
  return pending
}
