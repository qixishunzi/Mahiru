<script setup lang="ts">
import { computed, watchEffect } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
  NConfigProvider,
  NDialogProvider,
  NLoadingBarProvider,
  NMessageProvider,
  NNotificationProvider,
  darkTheme,
  dateEnUS,
  dateZhCN,
  enUS,
  zhCN,
} from 'naive-ui'
import { useUiStore } from '@/stores/ui'
import { useSystemStore } from '@/stores/system'
import { naiveOverrides } from '@/theme/naive'
import FeedbackBridge from '@/components/common/FeedbackBridge.vue'

const ui = useUiStore()
const system = useSystemStore()
const route = useRoute()
const { t, locale } = useI18n()

const theme = computed(() => (ui.isDark ? darkTheme : null))
const overrides = computed(() => naiveOverrides(ui.themeMode))
const naiveLocale = computed(() => (locale.value === 'zh-CN' ? zhCN : enUS))
const naiveDateLocale = computed(() => (locale.value === 'zh-CN' ? dateZhCN : dateEnUS))

// the browser tab shows the panel icon (a new upload changes its address)
watchEffect(() => {
  const href = `/branding/icon?v=${system.info?.icon_version ?? 0}`
  for (const el of document.querySelectorAll<HTMLLinkElement>('link[rel="icon"], link[rel="apple-touch-icon"]')) el.href = href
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
