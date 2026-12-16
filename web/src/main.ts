import { createApp } from 'vue'
import { createPinia } from 'pinia'
import App from './App.vue'
import { router } from './router'
import { ensureLocale, i18n, type Locale } from './i18n'
import { useUiStore } from './stores/ui'
import { ensureDarkTheme, ensureNaiveLocale } from './theme/runtime'
import { onUnauthorized } from './api'
import { teardownAdminSession, teardownUserSession } from './services/sessionTeardown'
import { installLabelToggle } from './utils/labelToggle'
import './styles/main.css'

const app = createApp(App)
const pinia = createPinia()
app.use(pinia)
app.use(i18n)
app.use(router)

const ui = useUiStore(pinia)
const initialLocale = i18n.global.locale.value as Locale
document.documentElement.lang = initialLocale
installLabelToggle()

// An expired session anywhere tears down cached state and sends the user to login.
onUnauthorized('admin', () => {
  teardownAdminSession(pinia)
  const cur = router.currentRoute.value
  if (cur.path !== '/login') void router.push({ path: '/login', query: { redirect: cur.fullPath } })
})
onUnauthorized('user', () => {
  teardownUserSession(pinia)
  const cur = router.currentRoute.value
  if (cur.path !== '/login') void router.push({ path: '/login', query: { redirect: cur.fullPath } })
})

// Keep the static boot screen (index.html) until the active locale bundle,
// active Naive UI theme/locale chunk, and the first navigation settle.
const bootTasks: Promise<unknown>[] = [
  ensureLocale(initialLocale).catch((e: unknown) => console.error(e)),
  router.isReady().catch((e: unknown) => console.error(e)),
]
if (ui.isDark) {
  bootTasks.push(ensureDarkTheme().catch((e: unknown) => console.error(e)))
}
if (initialLocale === 'zh-CN') {
  bootTasks.push(ensureNaiveLocale('zh-CN').catch((e: unknown) => console.error(e)))
}
void Promise.all(bootTasks)
  .then(() =>
    (i18n.global.locale.value as Locale) === 'zh-CN'
      ? ensureNaiveLocale('zh-CN').catch((e: unknown) => console.error(e))
      : undefined,
  )
  .finally(() => app.mount('#app'))
