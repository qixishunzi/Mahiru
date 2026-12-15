<script setup lang="ts">
import { computed, shallowRef, watch, watchEffect } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
  NConfigProvider,
  NDialogProvider,
  NLoadingBarProvider,
  NMessageProvider,
  NNotificationProvider,
  type GlobalTheme,
  type NDateLocale,
  type NLocale,
} from 'naive-ui'
import { useUiStore } from '@/stores/ui'
import { useSystemStore } from '@/stores/system'
import { naiveOverrides } from '@/theme/naive'
import FeedbackBridge from '@/components/common/FeedbackBridge.vue'

const ui = useUiStore()
const system = useSystemStore()
const route = useRoute()
const { t, locale } = useI18n()

// Lazy-load Naive UI dark theme only when dark mode is active so light-mode
// startups never download dark theme component styles.
const loadedDarkTheme = shallowRef<GlobalTheme | null>(null)
watch(
  () => ui.isDark,
  (dark) => {
    if (dark && !loadedDarkTheme.value) {
      void import('naive-ui/es/themes/dark').then((m) => {
        loadedDarkTheme.value = m.darkTheme
      })
    }
  },
  { immediate: true },
)
const theme = computed(() => (ui.isDark ? loadedDarkTheme.value : null))
const overrides = computed(() => naiveOverrides(ui.themeMode))

// Lazy-load only the active Naive UI locale pair and cache once loaded.
type NaiveLocalePair = { locale: NLocale; dateLocale: NDateLocale }
const naiveLocaleCache = new Map<'zh-CN' | 'en', NaiveLocalePair>()
const naivePair = shallowRef<NaiveLocalePair | null>(null)

async function loadNaiveLocale(key: 'zh-CN' | 'en'): Promise<NaiveLocalePair> {
  const cached = naiveLocaleCache.get(key)
  if (cached) return cached
  const [commonMod, dateMod] =
    key === 'zh-CN'
      ? await Promise.all([import('naive-ui/es/locales/common/zhCN'), import('naive-ui/es/locales/date/zhCN')])
      : await Promise.all([import('naive-ui/es/locales/common/enUS'), import('naive-ui/es/locales/date/enUS')])
  const pair: NaiveLocalePair = { locale: commonMod.default, dateLocale: dateMod.default }
  naiveLocaleCache.set(key, pair)
  return pair
}

watch(
  () => locale.value,
  (loc) => {
    const key = loc === 'zh-CN' ? 'zh-CN' : 'en'
    const cached = naiveLocaleCache.get(key)
    if (cached) {
      naivePair.value = cached
      return
    }
    void loadNaiveLocale(key).then((pair) => {
      if ((locale.value === 'zh-CN' ? 'zh-CN' : 'en') === key) naivePair.value = pair
    })
  },
  { immediate: true },
)

const naiveLocale = computed(() => naivePair.value?.locale ?? null)
const naiveDateLocale = computed(() => naivePair.value?.dateLocale ?? null)

// the browser tab shows the panel icon (a new upload changes its address); wait
// for system.info and only rewrite when a custom icon_version > 0 is present
watchEffect(() => {
  const ver = system.info?.icon_version ?? 0
  if (!system.info || ver <= 0) return
  const href = `/branding/icon?v=${ver}`
  for (const el of document.querySelectorAll<HTMLLinkElement>('link[rel="icon"], link[rel="apple-touch-icon"]')) {
    if (el.getAttribute('href') !== href) el.href = href
  }
})

watchEffect(() => {
  const site = system.info?.name || t('app.brand')
  const key = route.meta.title
  document.title = key ? `${t(key)} · ${site}` : site
})
</script>

<template>
  <NConfigProvider
    :theme="theme"
    :theme-overrides="overrides"
    :locale="naiveLocale"
    :date-locale="naiveDateLocale"
    inline-theme-disabled
  >
    <NLoadingBarProvider>
      <NDialogProvider>
        <NNotificationProvider placement="bottom-right" :max="4">
          <NMessageProvider placement="top">
            <FeedbackBridge />
            <RouterView />
          </NMessageProvider>
        </NNotificationProvider>
      </NDialogProvider>
    </NLoadingBarProvider>
  </NConfigProvider>
</template>
