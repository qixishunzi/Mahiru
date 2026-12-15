import { createApp } from 'vue'
import { createPinia } from 'pinia'
import App from './App.vue'
import { router } from './router'
import { ensureLocale, i18n, type Locale } from './i18n'
import { onUnauthorized } from './api'
import { teardownAdminSession, teardownUserSession } from './services/sessionTeardown'
import { installLabelToggle } from './utils/labelToggle'
import './styles/main.css'

const app = createApp(App)
const pinia = createPinia()
app.use(pinia)
app.use(i18n)
app.use(router)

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

// Keep the static boot screen (index.html) until both the active locale bundle
// and the first navigation (system info, session probe, lazy page chunk) settle.
void Promise.all([
  ensureLocale(initialLocale).catch((e: unknown) => console.error(e)),
  router.isReady().catch((e: unknown) => console.error(e)),
]).finally(() => app.mount('#app'))
