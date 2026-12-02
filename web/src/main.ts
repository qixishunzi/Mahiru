import { createApp } from 'vue'
import { createPinia } from 'pinia'
import { NInputNumber } from 'naive-ui'
import App from './App.vue'
import { router } from './router'
import { i18n } from './i18n'
import { onUnauthorized } from './api'
import { useAuthStore } from './stores/auth'
import { useUserAuthStore } from './stores/userAuth'
import { installLabelToggle } from './utils/labelToggle'
import './styles/main.css'

// Number fields have no − / + steppers anywhere: typing is quicker and the
// buttons crowd forms on phones. (Set before any component is created.)
;(NInputNumber.props as unknown as { showButton: { default: boolean } }).showButton.default = false

const app = createApp(App)
const pinia = createPinia()
app.use(pinia)
app.use(i18n)
app.use(router)

document.documentElement.lang = String(i18n.global.locale.value)
installLabelToggle()

// An expired session anywhere sends the user to the matching login page.
onUnauthorized('admin', () => {
  useAuthStore(pinia).clear()
  const cur = router.currentRoute.value
  if (cur.path !== '/login') void router.push({ path: '/login', query: { redirect: cur.fullPath } })
})
onUnauthorized('user', () => {
  useUserAuthStore(pinia).clear()
  const cur = router.currentRoute.value
  if (cur.path !== '/login') void router.push({ path: '/login', query: { redirect: cur.fullPath } })
})

// Keep the static boot screen (index.html) until the first navigation has
// resolved (system info, session probe, lazy page chunk), then mount.
void router
  .isReady()
  .catch((e: unknown) => console.error(e))
  .finally(() => app.mount('#app'))
